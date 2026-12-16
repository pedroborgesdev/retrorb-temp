import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { loadAPIEnv } from './api-env.mjs';
import { stampWindowsExecutable } from './stamp-win-exe.mjs';

const root = process.cwd();
const apiDir = resolve(root, 'api');
const env = loadAPIEnv(root, apiDir);
if (!env.CONSOLE_CATALOG_PATH) {
  env.CONSOLE_CATALOG_PATH = resolve(root, 'data/consoles-definitive.json');
}
if (!env.GOMEMLIMIT) {
  env.GOMEMLIMIT = '128MiB';
}
if (!env.GOGC) {
  env.GOGC = '50';
}

const usePrebuilt = process.argv.includes('--prebuilt');
const binaryName = process.platform === 'win32' ? 'retrorb-api.exe' : 'retrorb-api';
const binDir = resolve(apiDir, 'bin');
const defaultBinary = resolve(binDir, binaryName);
const configuredBinary = env.API_BIN ? resolve(root, env.API_BIN) : '';

let command = defaultBinary;
if (configuredBinary && existsSync(configuredBinary)) {
  command = configuredBinary;
} else if (!usePrebuilt || !existsSync(defaultBinary)) {
  mkdirSync(binDir, { recursive: true });
  const goArgs = ['build'];
  if (process.platform === 'win32') {
    goArgs.push('-ldflags=-s -w');
  }
  goArgs.push('-o', defaultBinary, './cmd/server');
  const buildRes = spawnSync('go', goArgs, {
    cwd: apiDir,
    stdio: 'inherit',
    env,
  });
  if (buildRes.status !== 0) {
    process.exit(buildRes.status ?? 1);
  }
  if (process.platform === 'win32') {
    await stampWindowsExecutable(defaultBinary, {
      root,
      description: 'Retrorb',
      productName: 'Retrorb',
      internalName: 'Retrorb',
      originalFilename: binaryName,
    });
  }
}

const child = spawn(command, [], { cwd: apiDir, stdio: 'inherit', env });
let shuttingDown = false;
let forceTimer = null;

function shutdown(signal) {
  if (shuttingDown || child.exitCode !== null) return;
  shuttingDown = true;
  try {
    child.kill(process.platform === 'win32' ? undefined : signal);
  } catch {
    return;
  }
  forceTimer = setTimeout(() => {
    if (child.exitCode !== null) return;
    try {
      if (process.platform === 'win32' && child.pid) {
        const killer = spawn('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
          stdio: 'ignore',
          windowsHide: true,
        });
        killer.unref();
      } else {
        child.kill('SIGKILL');
      }
    } catch {

    }
  }, 6000);
  forceTimer.unref();
}

child.on('error', (error) => {
  if (forceTimer) clearTimeout(forceTimer);
  console.error('Não foi possível iniciar a API Go:', error.message);
  process.exit(1);
});
child.on('exit', (code) => {
  if (forceTimer) clearTimeout(forceTimer);
  process.exit(shuttingDown ? 0 : (code ?? 0));
});

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => shutdown(signal));
}
