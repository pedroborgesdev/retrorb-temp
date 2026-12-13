// @ts-nocheck -- Kept as syntax-valid JS so Vitest can exercise the CJS Electron module directly.
import fs from 'node:fs';
import path from 'node:path';

export function resolveRetrorbPaths(opts) {
  const env = opts.env ?? process.env;
  const platform = opts.platform ?? process.platform;
  const dataDir = path.resolve(env.RETRORB_DATA_DIR?.trim() || path.join(opts.appDataDir, 'retrorb'));
  const romsDir = path.resolve(env.RETRORB_ROMS_DIR?.trim() || path.join(dataDir, 'roms'));
  const emulatorsDir = path.resolve(env.RETRORB_EMULATORS_DIR?.trim() || path.join(dataDir, 'emulators'));
  const pluginsDir = path.resolve(env.PROVIDER_MANIFEST_DIR?.trim() || path.join(dataDir, 'plugins'));
  const logsDir = path.resolve(env.RETRORB_LOGS_DIR?.trim() || path.join(dataDir, 'logs'));

  const catalogPath = opts.isPackaged
    ? path.join(opts.resourcesPath, 'data', 'consoles-definitive.json')
    : path.join(opts.appPath, 'data', 'consoles-definitive.json');

  const binName = platform === 'win32' ? 'retrorb-api.exe' : 'retrorb-api';
  const apiBinaryPath = opts.isPackaged
    ? path.join(opts.resourcesPath, 'api', binName)
    : path.join(opts.appPath, 'api', 'bin', binName);

  return {
    dataDir,
    romsDir,
    emulatorsDir,
    pluginsDir,
    logsDir,
    catalogPath,
    apiBinaryPath,
  };
}

export function ensureRetrorbDirectories(paths) {
  for (const dir of [paths.dataDir, paths.romsDir, paths.emulatorsDir, paths.pluginsDir, paths.logsDir]) {
    if (!dir) continue;
    fs.mkdirSync(dir, { recursive: true });
  }
}

function withinRoot(root, candidate) {
  return candidate === root || candidate.startsWith(root + path.sep);
}

export function isWithinAllowedDirs(candidate, allowedRoots) {
  const target = path.resolve(candidate);
  const existsTarget = fs.existsSync(target);

  for (const rawRoot of allowedRoots) {
    const root = path.resolve(rawRoot);
    if (!withinRoot(root, target)) continue;
    if (!fs.existsSync(root) || !existsTarget) return true;
    try {
      if (withinRoot(fs.realpathSync(root), fs.realpathSync(target))) {
        return true;
      }
    } catch {
      return false;
    }
  }
  return false;
}
