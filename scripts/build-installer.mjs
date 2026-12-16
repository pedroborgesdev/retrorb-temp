import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync } from 'node:fs';
import { resolve } from 'node:path';
import { stampWindowsExecutable } from './stamp-win-exe.mjs';

const stubOnly = process.argv.includes('--stub-only');
const root = process.cwd();
const pkg = JSON.parse(readFileSync(resolve(root, 'package.json'), 'utf8'));
const version = String(pkg.version || '0.1.3').trim();
const archArg = process.argv.find((arg) => arg.startsWith('--arch='))?.slice('--arch='.length);
const arch = (archArg || process.env.TARGET_ARCH || 'x64').trim();
const goArchMap = {
  x64: 'amd64',
  arm64: 'arm64',
  ia32: '386',
};
const goArch = goArchMap[arch];
if (!goArch) {
  console.error(`Arquitetura não suportada para o Retrorb Setup: ${arch}`);
  process.exit(1);
}
const setupName = `retrorb_setup_${version}_${arch}.exe`;
const installerDir = resolve(root, 'packaging', 'windows', 'setup');
const viteConfigPath = resolve(root, 'packaging', 'windows', 'vite.config.ts');
const releaseDir = resolve(root, 'release');
mkdirSync(releaseDir, { recursive: true });

console.log('Compilando interface do Retrorb Setup...');
const viteBin = resolve(root, 'node_modules/vite/bin/vite.js');
const uiRes = spawnSync(process.execPath, [viteBin, 'build', '--config', viteConfigPath], {
  cwd: root,
  stdio: 'inherit',
});
if (uiRes.status !== 0) {
  process.exit(uiRes.status ?? 1);
}

const stubPath = resolve(releaseDir, `retrorb_setup_${version}_${arch}.stub.exe`);
const outputPath = resolve(releaseDir, setupName);
console.log(`Compilando stub do Retrorb Setup (windows/${goArch} v${version})...`);
const goRes = spawnSync(
  'go',
  ['build', `-ldflags=-s -w -H=windowsgui -X main.embeddedVersion=${version}`, '-o', stubPath, '.'],
  {
    cwd: installerDir,
    stdio: 'inherit',
    env: { ...process.env, GOOS: 'windows', GOARCH: goArch, CGO_ENABLED: '0' },
  },
);
if (goRes.status !== 0) {
  if (goRes.error) console.error(goRes.error.message);
  process.exit(goRes.status ?? 1);
}

await stampWindowsExecutable(stubPath, {
  root,
  description: 'Retrorb Setup',
  productName: 'Retrorb',
  internalName: 'retrorb_setup',
  originalFilename: setupName,
});

const unpackedDir = resolve(releaseDir, 'win-unpacked');
const unpackedExe = resolve(unpackedDir, 'Retrorb.exe');

if (existsSync(unpackedExe)) {
  console.log(`Empacotando payload offline a partir de: ${unpackedDir}`);
  const packRes = spawnSync(
    'go',
    ['run', './cmd/pack', '--stub', stubPath, '--dir', unpackedDir, '--out', outputPath, '--version', version],
    {
      cwd: installerDir,
      stdio: 'inherit',
    },
  );
  rmSync(stubPath, { force: true });
  if (packRes.status !== 0) {
    if (packRes.error) console.error(packRes.error.message);
    process.exit(packRes.status ?? 1);
  }
} else if (stubOnly) {
  rmSync(outputPath, { force: true });
  renameSync(stubPath, outputPath);
  console.log(`Modo --stub-only: gerado stub sem payload em ${outputPath}`);
} else {
  rmSync(stubPath, { force: true });
  console.error(`Pasta empacotada não encontrada em ${unpackedDir}. Rode "npm run dist:win" para gerar o instalador offline completo ou passe --stub-only.`);
  process.exit(1);
}

console.log(`Retrorb Setup offline gerado em: ${outputPath}`);
