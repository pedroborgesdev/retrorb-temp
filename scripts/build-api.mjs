import { spawnSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { stampWindowsExecutable } from './stamp-win-exe.mjs';

const options = new Map();
for (const arg of process.argv.slice(2)) {
  const match = /^--(platform|arch)=(.+)$/.exec(arg);
  if (!match) {
    console.error(`Argumento inválido: ${arg}. Use --platform=windows|linux e --arch=amd64|arm64.`);
    process.exit(1);
  }
  options.set(match[1], match[2]);
}

const platforms = { win32: 'windows', linux: 'linux', darwin: 'darwin' };
const architectures = { x64: 'amd64', arm64: 'arm64', ia32: '386', arm: 'arm' };
const targetOS = options.get('platform') ?? process.env.GOOS ?? platforms[process.platform];
const targetArch = options.get('arch') ?? process.env.GOARCH ?? architectures[process.arch];
if (!['windows', 'linux', 'darwin'].includes(targetOS) || !['amd64', 'arm64', '386', 'arm'].includes(targetArch)) {
  console.error(`Plataforma ou arquitetura não suportada: ${targetOS}/${targetArch}.`);
  process.exit(1);
}

const root = process.cwd();
const apiDir = resolve(root, 'api');
const binDir = resolve(apiDir, 'bin');
mkdirSync(binDir, { recursive: true });

const binaryName = targetOS === 'windows' ? 'retrorb-api.exe' : 'retrorb-api';
const outputPath = resolve(binDir, binaryName);

const goArgs = ['build'];
if (targetOS === 'windows') {
  goArgs.push('-ldflags=-s -w -H=windowsgui');
}
goArgs.push('-o', outputPath, './cmd/server');

console.log(`Compilando API para ${targetOS}/${targetArch}: ${outputPath}`);
const res = spawnSync('go', goArgs, {
  cwd: apiDir,
  stdio: 'inherit',
  env: { ...process.env, GOOS: targetOS, GOARCH: targetArch, CGO_ENABLED: '0' },
});

if (res.status !== 0) {
  if (res.error) console.error(res.error.message);
  process.exit(res.status ?? 1);
}

if (targetOS === 'windows') {
  await stampWindowsExecutable(outputPath, {
    root,
    description: 'Retrorb',
    productName: 'Retrorb',
    internalName: 'Retrorb',
    originalFilename: binaryName,
  });
}
