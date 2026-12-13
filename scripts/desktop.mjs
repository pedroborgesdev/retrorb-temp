import { spawn, spawnSync } from 'node:child_process';
import net from 'node:net';
import { resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { loadEnv } from 'vite';
import electron from 'electron';
import { loadAPIEnv } from './api-env.mjs';

const devMode = process.argv.includes('--dev');
const root = process.cwd();
const apiDir = resolve(root, 'api');
const env = devMode
  ? loadAPIEnv(root, apiDir)
  : { ...loadEnv('production', root, ''), ...process.env };

function listenLoopback(port) {
  return new Promise((resolvePort, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.once('error', reject);
    srv.listen(port, '127.0.0.1', () => {
      const addr = srv.address();
      const chosen = addr && typeof addr === 'object' ? String(addr.port) : String(port);
      srv.close(() => resolvePort(chosen));
    });
  });
}

async function findFreeLoopbackPort(preferredPort) {
  const numeric = Number(preferredPort) || 5000;
  try {
    return await listenLoopback(numeric);
  } catch {
    const fallback = await listenLoopback(0);
    console.warn(`Porta ${numeric} já está em uso; iniciando API na porta livre ${fallback}.`);
    return fallback;
  }
}

env.API_PORT = await findFreeLoopbackPort(env.API_PORT || '5000');

function runStep(args, label) {
  const res = spawnSync(process.execPath, args, { cwd: root, stdio: 'inherit', env });
  if (res.status !== 0) {
    throw new Error(`${label} falhou com código ${res.status ?? 1}.`);
  }
}

if (devMode) {
  runStep(['scripts/icons.mjs'], 'Geração de ícones');
  runStep([resolve(root, 'node_modules/typescript/bin/tsc'), '-p', 'tsconfig.electron.json'], 'Compilação do Electron');
}

const apiArgs = devMode ? ['scripts/api.mjs'] : ['scripts/api.mjs', '--prebuilt'];
const api = spawn(process.execPath, apiArgs, { cwd: root, stdio: 'inherit', env });
const web = devMode
  ? spawn(process.execPath, [resolve(root, 'node_modules/vite/bin/vite.js'), '--host', '127.0.0.1'], {
      cwd: root,
      stdio: 'inherit',
      env,
    })
  : null;

let desktop;
let stopping = false;
let forceKillTimer = null;

function killChild(child, signal) {
  if (!child || child.exitCode !== null) return;
  try {
    child.kill(process.platform === 'win32' && signal !== 'SIGKILL' ? undefined : signal);
  } catch {
    // Ignore if already exited.
  }
}

function stop(code) {
  if (stopping) return;
  stopping = true;
  killChild(desktop, 'SIGTERM');
  killChild(web, 'SIGTERM');
  killChild(api, 'SIGTERM');
  process.exitCode = code;

  forceKillTimer = setTimeout(() => {
    killChild(desktop, 'SIGKILL');
    killChild(web, 'SIGKILL');
    killChild(api, 'SIGKILL');
  }, 7000);
  forceKillTimer.unref();
}

function maybeClearForceTimer() {
  const allExited =
    (!desktop || desktop.exitCode !== null) &&
    (!web || web.exitCode !== null) &&
    api.exitCode !== null;
  if (allExited && forceKillTimer) {
    clearTimeout(forceKillTimer);
    forceKillTimer = null;
  }
}

api.on('error', (error) => { console.error(error.message); stop(1); });
api.on('exit', (code) => { maybeClearForceTimer(); if (!stopping) stop(code || 1); });
if (web) {
  web.on('error', (error) => { console.error(error.message); stop(1); });
  web.on('exit', (code) => { maybeClearForceTimer(); if (!stopping) stop(code || 1); });
}
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => stop(0));

async function waitForEndpoint(url, check, deadline, failureMessage) {
  while (!stopping && Date.now() < deadline) {
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(1000) });
      if (await check(response)) return;
    } catch { /* Service may still be starting. */ }
    await delay(200);
  }
  if (!stopping) throw new Error(failureMessage);
}

try {
  const deadline = Date.now() + 20_000;
  const apiHealthUrl = `http://127.0.0.1:${env.API_PORT || '5000'}/api/health`;
  const checks = [
    waitForEndpoint(
      apiHealthUrl,
      async (response) => response.ok && (await response.json()).status === 'ok',
      deadline,
      'A API não iniciou. Confira a porta configurada e o runtime Go.',
    ),
  ];
  if (devMode) {
    checks.push(
      waitForEndpoint(
        'http://127.0.0.1:5173/',
        async (response) => response.ok,
        deadline,
        'O servidor Vite (http://127.0.0.1:5173/) não iniciou a tempo.',
      ),
    );
  }
  await Promise.all(checks);
  if (stopping) process.exit(1);

  const desktopEnv = { ...env };
  // Presence of this variable, even when empty, makes Electron run as plain Node.
  // require("electron") then returns the executable path and app is undefined.
  delete desktopEnv.ELECTRON_RUN_AS_NODE;

  const electronArgs = devMode ? ['.', '--dev'] : ['.'];
  desktop = spawn(electron, electronArgs, { cwd: root, stdio: 'inherit', env: desktopEnv });
  desktop.on('error', (error) => { console.error(error.message); stop(1); });
  desktop.on('exit', (code) => { maybeClearForceTimer(); stop(code || 0); });
} catch (error) {
  console.error(error.message);
  stop(1);
}
