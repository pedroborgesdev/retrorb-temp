import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

const root = process.cwd();
const pkg = JSON.parse(readFileSync(resolve(root, 'package.json'), 'utf8'));
const version = String(pkg.version || '0.1.0').trim();
const archArg = process.argv.find((arg) => arg.startsWith('--arch='))?.slice('--arch='.length);
const arch = (archArg || process.env.TARGET_ARCH || 'x64').trim();
const tag = (process.env.GITHUB_REF_NAME || process.env.RELEASE_TAG || `v${version}`).trim();
const owner = process.env.GITHUB_REPOSITORY_OWNER || 'pedroborgesdev';
const repo = (process.env.GITHUB_REPOSITORY?.split('/')[1] || 'retrorb-temp').trim();

const releaseDir = resolve(root, 'release');
mkdirSync(releaseDir, { recursive: true });

const setupName = `retrorb_setup_${version}_${arch}.exe`;
const setupPath = resolve(releaseDir, setupName);
if (!existsSync(setupPath)) {
  console.error(`Instalador não encontrado: ${setupPath}`);
  process.exit(1);
}

const buf = readFileSync(setupPath);
const setupSha512 = createHash('sha512').update(buf).digest('base64');
const setupSize = statSync(setupPath).size;
const baseDownloadUrl = `https://github.com/${owner}/${repo}/releases/download/${encodeURIComponent(tag)}`;

const manifest = {
  version,
  tag,
  releaseDate: new Date().toISOString(),
  setupName,
  setupUrl: `${baseDownloadUrl}/${encodeURIComponent(setupName)}`,
  setupSha512,
  setupSize,
};

const outPath = resolve(releaseDir, 'win-update-manifest.json');
writeFileSync(outPath, `${JSON.stringify(manifest, null, 2)}\n`, 'utf8');
console.log(`Manifesto Windows gerado: ${outPath}`);
