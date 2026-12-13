import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';
import type { resolveRetrorbPaths } from './paths.cjs';

export type RetrorbPaths = ReturnType<typeof resolveRetrorbPaths>;

export interface ApiSidecarOptions {
  paths: RetrorbPaths;
  port?: string;
}

function listenLoopback(port: number): Promise<string> {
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

async function findFreeLoopbackPort(preferredPort: string): Promise<string> {
  const numeric = Number(preferredPort) || 5000;
  try {
    return await listenLoopback(numeric);
  } catch {
    return listenLoopback(0);
  }
}

export class ApiSidecar {
  private readonly paths: RetrorbPaths;
  private port: string;
  private child: ChildProcess | null = null;
  private stopping = false;

  constructor(options: ApiSidecarOptions) {
    this.paths = options.paths;
    this.port = options.port || process.env.API_PORT || '5000';
  }

  getPort(): string {
    return this.port;
  }

  private get healthUrl(): string {
    return `http://127.0.0.1:${this.port}/api/health`;
  }

  async start(): Promise<void> {
    if (this.child && this.child.exitCode === null) return;
    if (!fs.existsSync(this.paths.apiBinaryPath)) {
      throw new Error(`API binary not found at: ${this.paths.apiBinaryPath}`);
    }

    this.port = await findFreeLoopbackPort(this.port);
    this.stopping = false;
    const env: NodeJS.ProcessEnv = {
      ...process.env,
      API_PORT: this.port,
      RETRORB_DATA_DIR: this.paths.dataDir,
      RETRORB_ROMS_DIR: this.paths.romsDir,
      RETRORB_EMULATORS_DIR: this.paths.emulatorsDir,
      RETRORB_LOGS_DIR: this.paths.logsDir,
      PROVIDER_MANIFEST_DIR: this.paths.pluginsDir,
      CONSOLE_CATALOG_PATH: this.paths.catalogPath,
      GOMEMLIMIT: process.env.GOMEMLIMIT || '256MiB',
      CORS_ORIGINS: process.env.CORS_ORIGINS || 'null,file://,http://127.0.0.1:5173,http://localhost:5173',
    };

    const proc = spawn(this.paths.apiBinaryPath, [], {
      cwd: this.paths.dataDir,
      env,
      stdio: 'ignore',
      windowsHide: true,
    });
    this.child = proc;

    let spawnError: Error | null = null;
    proc.once('error', (err) => {
      spawnError = err;
    });

    const deadline = Date.now() + 15_000;
    while (!this.stopping && Date.now() < deadline) {
      if (spawnError) {
        throw spawnError;
      }
      if (proc.exitCode !== null) {
        throw new Error(`API exited unexpectedly during startup (code ${proc.exitCode}).`);
      }
      try {
        const res = await fetch(this.healthUrl, { signal: AbortSignal.timeout(1000) });
        if (res.ok) {
          const body = (await res.json()) as { status?: string };
          if (body?.status === 'ok') return;
        }
      } catch {
        // API may still be starting up.
      }
      await delay(150);
    }

    throw new Error('Timed out waiting for local API startup.');
  }

  async stop(): Promise<void> {
    this.stopping = true;
    const proc = this.child;
    if (!proc || proc.exitCode !== null) {
      this.child = null;
      return;
    }

    const exited = new Promise<void>((resolve) => {
      proc.once('exit', () => resolve());
    });

    try {
      proc.kill(process.platform === 'win32' ? undefined : 'SIGTERM');
    } catch {
      this.child = null;
      return;
    }

    const winner = await Promise.race([
      exited.then(() => 'exited' as const),
      delay(6000).then(() => 'timeout' as const),
    ]);

    if (winner === 'timeout' && proc.exitCode === null) {
      try {
        if (process.platform === 'win32' && proc.pid) {
          const killer = spawn('taskkill', ['/PID', String(proc.pid), '/T', '/F'], {
            stdio: 'ignore',
            windowsHide: true,
          });
          killer.unref();
        } else {
          proc.kill('SIGKILL');
        }
      } catch {
        // Ignore if process already exited.
      }
      await Promise.race([exited, delay(1500)]);
    }

    this.child = null;
  }

  async isGameRunning(): Promise<boolean> {
    try {
      const res = await fetch(this.healthUrl, { signal: AbortSignal.timeout(1500) });
      if (!res.ok) return false;
      const body = (await res.json()) as { game_running?: boolean };
      return Boolean(body?.game_running);
    } catch {
      return false;
    }
  }
}
