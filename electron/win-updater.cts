// @ts-nocheck -- Kept as syntax-valid JS so Vitest can exercise the CJS Electron module directly.
import { spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import { mkdir, open, rename, unlink } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const DEFAULT_STABLE_MANIFEST_URL =
  'https://github.com/pedroborgesdev/retrorb-temp/releases/latest/download/win-update-manifest.json';
const DEFAULT_RELEASES_API_URL = 'https://api.github.com/repos/pedroborgesdev/retrorb-temp/releases?per_page=15';

function parseSemver(raw) {
  const cleaned = raw.trim().replace(/^v/i, '').split('+')[0] ?? '';
  const dashIdx = cleaned.indexOf('-');
  const core = dashIdx >= 0 ? cleaned.slice(0, dashIdx) : cleaned;
  const prePart = dashIdx >= 0 ? cleaned.slice(dashIdx + 1) : '';
  const [maj = '0', min = '0', pat = '0'] = core.split('.');
  return {
    major: Number.parseInt(maj, 10) || 0,
    minor: Number.parseInt(min, 10) || 0,
    patch: Number.parseInt(pat, 10) || 0,
    pre: prePart ? prePart.split('.').filter(Boolean) : [],
  };
}

/**
 * @param {string} a
 * @param {string} b
 * @returns {number}
 */
export function compareSemver(a, b) {
  const pa = parseSemver(a);
  const pb = parseSemver(b);
  if (pa.major !== pb.major) return pa.major > pb.major ? 1 : -1;
  if (pa.minor !== pb.minor) return pa.minor > pb.minor ? 1 : -1;
  if (pa.patch !== pb.patch) return pa.patch > pb.patch ? 1 : -1;

  if (pa.pre.length === 0 && pb.pre.length === 0) return 0;
  if (pa.pre.length === 0) return 1;
  if (pb.pre.length === 0) return -1;

  const len = Math.max(pa.pre.length, pb.pre.length);
  for (let i = 0; i < len; i += 1) {
    const segA = pa.pre[i];
    const segB = pb.pre[i];
    if (segA === undefined) return -1;
    if (segB === undefined) return 1;
    const numA = /^\d+$/.test(segA) ? Number(segA) : null;
    const numB = /^\d+$/.test(segB) ? Number(segB) : null;
    if (numA !== null && numB !== null) {
      if (numA !== numB) return numA > numB ? 1 : -1;
    } else if (numA !== null) {
      return -1;
    } else if (numB !== null) {
      return 1;
    } else if (segA !== segB) {
      return segA > segB ? 1 : -1;
    }
  }
  return 0;
}

function isAllowedManifestUrl(rawUrl) {
  try {
    const parsed = new URL(rawUrl);
    if (parsed.protocol === 'https:') return true;
    return parsed.protocol === 'http:' && (parsed.hostname === '127.0.0.1' || parsed.hostname === 'localhost');
  } catch {
    return false;
  }
}

function validateManifest(raw) {
  if (!raw || typeof raw !== 'object') {
    throw new Error('Manifesto de atualização inválido.');
  }
  const version = typeof raw.version === 'string' ? raw.version.trim() : '';
  const setupUrl = typeof raw.setupUrl === 'string' ? raw.setupUrl.trim() : '';
  const setupSha512 = typeof raw.setupSha512 === 'string' ? raw.setupSha512.trim() : '';
  if (!version || !setupUrl || !setupSha512 || !isAllowedManifestUrl(setupUrl)) {
    throw new Error('Manifesto de atualização incompleto ou inválido.');
  }
  return {
    version,
    tag: typeof raw.tag === 'string' ? raw.tag.trim() : `v${version}`,
    releaseDate: typeof raw.releaseDate === 'string' ? raw.releaseDate : new Date().toISOString(),
    releaseNotes: typeof raw.releaseNotes === 'string' && raw.releaseNotes.trim() ? raw.releaseNotes.trim() : undefined,
    setupName:
      typeof raw.setupName === 'string' && raw.setupName.trim()
        ? path.basename(raw.setupName.trim())
        : `retrorb_setup_${version}_x64.exe`,
    setupUrl,
    setupSha512,
    setupSize: typeof raw.setupSize === 'number' && Number.isFinite(raw.setupSize) ? raw.setupSize : 0,
  };
}

export async function fetchWindowsManifest(options) {
  const headers = {
    Accept: 'application/json',
    'User-Agent': 'Retrorb-Updater/1.0',
  };

  let manifestUrl = options.stableManifestUrl ?? DEFAULT_STABLE_MANIFEST_URL;
  let releaseBodyNotes;

  if (options.channel === 'beta') {
    const apiRes = await options.fetcher(options.releasesApiUrl ?? DEFAULT_RELEASES_API_URL, {
      headers: { ...headers, Accept: 'application/vnd.github+json' },
    });
    if (!apiRes.ok) {
      throw new Error(`HTTP ${apiRes.status} ao consultar releases beta.`);
    }
    const releases = await apiRes.json();
    const match = Array.isArray(releases)
      ? releases.find(
          (r) =>
            !r.draft &&
            Array.isArray(r.assets) &&
            r.assets.some((a) => a.name === 'win-update-manifest.json' && a.browser_download_url),
        )
      : undefined;
    const assetUrl = match?.assets?.find((a) => a.name === 'win-update-manifest.json')?.browser_download_url;
    if (!assetUrl || !isAllowedManifestUrl(assetUrl)) {
      throw new Error('Cannot find win-update-manifest.json (404)');
    }
    manifestUrl = assetUrl;
    if (typeof match?.body === 'string' && match.body.trim()) {
      releaseBodyNotes = match.body.trim();
    }
  }

  const res = await options.fetcher(manifestUrl, { headers });
  if (!res.ok) {
    if (res.status === 404) {
      throw new Error('Cannot find win-update-manifest.json (404)');
    }
    throw new Error(`HTTP ${res.status} ao baixar manifesto de atualização.`);
  }
  const json = await res.json();
  const parsed = validateManifest(json);
  if (!parsed.releaseNotes && releaseBodyNotes) {
    parsed.releaseNotes = releaseBodyNotes;
  }
  return parsed;
}

/**
 * @param {Buffer} computedDigest
 * @param {string} expected
 * @returns {boolean}
 */
export function verifySha512Matches(computedDigest, expected) {
  const trimmed = expected.trim();
  if (!trimmed || computedDigest.length !== 64) return false;
  let expectedBuf = null;
  if (/^[0-9a-f]{128}$/i.test(trimmed)) {
    expectedBuf = Buffer.from(trimmed, 'hex');
  } else {
    const b64 = Buffer.from(trimmed, 'base64');
    if (b64.length === 64) expectedBuf = b64;
  }
  if (!expectedBuf || expectedBuf.length !== computedDigest.length) return false;
  return crypto.timingSafeEqual(computedDigest, expectedBuf);
}

async function downloadAndVerifyFile(url, expectedSha512, destPath, expectedSize, fetcher, onProgress) {
  if (!isAllowedManifestUrl(url)) {
    throw new Error('URL de atualização não permitida.');
  }
  await mkdir(path.dirname(destPath), { recursive: true });
  const partPath = `${destPath}.part`;

  const response = await fetcher(url, { headers: { 'User-Agent': 'Retrorb-Updater/1.0' } });
  if (!response.ok || !response.body) {
    throw new Error(`HTTP ${response.status} ao baixar atualização.`);
  }

  const headerLen = Number(response.headers.get('Content-Length') || '0');
  const totalBytes = headerLen > 0 ? headerLen : expectedSize;
  const reader = response.body.getReader();
  const hash = crypto.createHash('sha512');
  const file = await open(partPath, fs.constants.O_CREAT | fs.constants.O_TRUNC | fs.constants.O_WRONLY);

  let transferredBytes = 0;
  let lastEmit = 0;

  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      await file.write(value);
      hash.update(value);
      transferredBytes += value.byteLength;

      const now = Date.now();
      if (onProgress && (now - lastEmit >= 80 || (totalBytes > 0 && transferredBytes >= totalBytes))) {
        lastEmit = now;
        const percent = totalBytes > 0 ? Math.max(0, Math.min(99, Math.round((transferredBytes / totalBytes) * 100))) : 0;
        onProgress({ percent, transferredBytes, totalBytes });
      }
    }
    await file.close();
  } catch (err) {
    await file.close().catch(() => undefined);
    await unlink(partPath).catch(() => undefined);
    throw err;
  }

  if (!verifySha512Matches(hash.digest(), expectedSha512)) {
    await unlink(partPath).catch(() => undefined);
    throw new Error('Falha na verificação de integridade SHA-512 do instalador.');
  }

  onProgress?.({ percent: 100, transferredBytes, totalBytes });

  await unlink(destPath).catch(() => undefined);
  await rename(partPath, destPath);
}

export async function downloadWindowsUpdateSetup(manifest, tempDir, fetcher, onProgress) {
  const safeVersion = String(manifest.version || 'latest').replace(/[^\w.-]/g, '_');
  const rawName = typeof manifest.setupName === 'string' ? path.basename(manifest.setupName.trim()) : '';
  const sanitizedName = rawName.replace(/[^\w.-]/g, '_');
  const fileName =
    sanitizedName && /\.exe$/i.test(sanitizedName) ? sanitizedName : `retrorb_setup_${safeVersion}_x64.exe`;
  const setupPath = path.join(tempDir, fileName);
  await downloadAndVerifyFile(manifest.setupUrl, manifest.setupSha512, setupPath, manifest.setupSize, fetcher, onProgress);
  return { setupPath };
}

export function spawnWindowsUpdaterAndQuit(options) {
  const args = [
    '--update',
    '--target',
    options.installDir,
    '--version',
    options.version,
    '--wait-pid',
    String(options.waitPid ?? process.pid),
    '--launch',
  ];

  const child = spawn(options.setupPath, args, {
    cwd: os.tmpdir(),
    detached: true,
    stdio: 'ignore',
    windowsHide: false,
  });
  child.unref();
  options.quitApp();
}
