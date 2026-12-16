import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { autoUpdater } from 'electron-updater';
import {
  compareSemver,
  downloadWindowsUpdateSetup,
  fetchWindowsManifest,
  spawnWindowsUpdaterAndQuit,
} from './win-updater.cjs';

export interface WindowsUpdateManifest {
  version: string;
  tag: string;
  releaseDate: string;
  releaseNotes?: string;
  setupName: string;
  setupUrl: string;
  setupSha512: string;
  setupSize: number;
}

export type WindowsFetcher = (
  url: string,
  init?: { headers?: Record<string, string>; signal?: AbortSignal },
) => Promise<Response>;

export type UpdateChannel = 'stable' | 'beta';

export type AppUpdateStatus =
  | 'unsupported'
  | 'idle'
  | 'checking'
  | 'available'
  | 'downloading'
  | 'downloaded'
  | 'not-available'
  | 'error';

export type AppUpdateUnsupportedReason = 'dev_mode' | 'linux_non_appimage' | null;

export interface AppUpdateState {
  status: AppUpdateStatus;
  currentVersion: string;
  availableVersion: string | null;
  releaseNotes: string | null;
  releaseUrl: string;
  progressPercent: number;
  transferredBytes: number;
  totalBytes: number;
  channel: UpdateChannel;
  error: string | null;
  lastCheckedAt: string | null;
  canInstall: boolean;
  unsupportedReason: AppUpdateUnsupportedReason;
}

export interface InstallUpdateResult {
  ok: boolean;
  reason?: 'game_running' | 'downloads_active' | 'not_ready';
}

export interface AppUpdaterManagerOptions {
  dataDir: string;
  currentVersion: string;
  isPackaged: boolean;
  hasActiveDownloads: () => boolean;
  isGameRunning: () => Promise<boolean>;
  stopSidecar: () => Promise<void>;
  fetcher?: WindowsFetcher;
  quitApp?: () => void;
  installDir?: string;
}

const DEFAULT_RELEASES_URL = 'https://github.com/pedroborgesdev/retrorb-temp/releases';

function formatUpdaterError(err: unknown): string {
  const raw = err instanceof Error ? err.message : String(err);
  if (/Cannot find (?:latest(?:-linux)?\.yml|win-update-manifest\.json)/i.test(raw) && /\b404\b/.test(raw)) {
    return 'A atualização mais recente ainda está sendo publicada para este sistema. Tente novamente em alguns minutos.';
  }
  const withoutStack = raw.split(/\s+at\s+\S+\s*\(/)[0] ?? raw;
  const withoutHeaders = withoutStack.split(/\s*Headers:\s*\{/)[0] ?? withoutStack;
  const firstLine = withoutHeaders
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)[0];
  const cleaned = (firstLine || raw).replace(/\s+/g, ' ').trim();
  return cleaned.length > 240 ? `${cleaned.slice(0, 237)}...` : cleaned;
}

function normalizeReleaseNotes(raw: unknown): string | null {
  if (typeof raw === 'string') {
    const trimmed = raw.trim();
    return trimmed || null;
  }
  if (Array.isArray(raw)) {
    const joined = raw
      .map((entry) => {
        if (entry && typeof entry === 'object' && 'note' in entry && typeof entry.note === 'string') {
          return entry.note.trim();
        }
        return '';
      })
      .filter(Boolean)
      .join('\n\n');
    return joined || null;
  }
  return null;
}

export class AppUpdaterManager {
  private readonly options: AppUpdaterManagerOptions;
  private readonly configPath: string;
  private readonly listeners = new Set<(state: AppUpdateState) => void>();
  private readonly useWinCustomUpdater = process.platform === 'win32';
  private state: AppUpdateState;
  private initialTimer: ReturnType<typeof setTimeout> | null = null;
  private installing = false;
  private winManifest: WindowsUpdateManifest | null = null;
  private winSetupPath: string | null = null;

  constructor(options: AppUpdaterManagerOptions) {
    this.options = options;
    this.configPath = path.join(options.dataDir, 'updater.json');

    const channel = this.loadChannel();
    const canInstall =
      options.isPackaged && (process.platform === 'win32' || Boolean(process.env.APPIMAGE));
    const unsupportedReason: AppUpdateUnsupportedReason = !options.isPackaged
      ? 'dev_mode'
      : !canInstall && process.platform === 'linux'
        ? 'linux_non_appimage'
        : null;

    this.state = {
      status: options.isPackaged ? 'idle' : 'unsupported',
      currentVersion: options.currentVersion,
      availableVersion: null,
      releaseNotes: null,
      releaseUrl: DEFAULT_RELEASES_URL,
      progressPercent: 0,
      transferredBytes: 0,
      totalBytes: 0,
      channel,
      error: null,
      lastCheckedAt: null,
      canInstall,
      unsupportedReason,
    };

    if (!this.useWinCustomUpdater) {
      autoUpdater.autoDownload = false;
      autoUpdater.autoInstallOnAppQuit = false;
      autoUpdater.allowPrerelease = channel === 'beta';
      autoUpdater.allowDowngrade = false;
      this.registerListeners();
    }
  }

  private loadChannel(): UpdateChannel {
    try {
      if (fs.existsSync(this.configPath)) {
        const parsed = JSON.parse(fs.readFileSync(this.configPath, 'utf8')) as { channel?: string };
        if (parsed?.channel === 'beta') return 'beta';
      }
    } catch {

    }
    return 'stable';
  }

  private saveChannel(channel: UpdateChannel): void {
    try {
      fs.mkdirSync(path.dirname(this.configPath), { recursive: true });
      fs.writeFileSync(this.configPath, JSON.stringify({ channel }, null, 2) + '\n', 'utf8');
    } catch {

    }
  }

  private emit(): void {
    const snap = this.getState();
    for (const listener of this.listeners) {
      listener(snap);
    }
  }

  private updateState(patch: Partial<AppUpdateState>): void {
    this.state = { ...this.state, ...patch };
    this.emit();
  }

  private registerListeners(): void {
    autoUpdater.on('checking-for-update', () => {
      this.updateState({
        status: 'checking',
        error: null,
      });
    });

    autoUpdater.on('update-available', (info) => {
      const version = typeof info?.version === 'string' ? info.version : null;
      this.updateState({
        status: 'available',
        availableVersion: version,
        releaseNotes: normalizeReleaseNotes(info?.releaseNotes),
        releaseUrl: version ? `${DEFAULT_RELEASES_URL}/tag/v${version.replace(/^v/i, '')}` : DEFAULT_RELEASES_URL,
        progressPercent: 0,
        transferredBytes: 0,
        totalBytes: 0,
        error: null,
        lastCheckedAt: new Date().toISOString(),
      });
    });

    autoUpdater.on('update-not-available', () => {
      this.updateState({
        status: 'not-available',
        availableVersion: null,
        releaseNotes: null,
        progressPercent: 0,
        transferredBytes: 0,
        totalBytes: 0,
        error: null,
        lastCheckedAt: new Date().toISOString(),
      });
    });

    autoUpdater.on('download-progress', (progress) => {
      this.updateState({
        status: 'downloading',
        progressPercent: Math.max(0, Math.min(100, Math.round(progress.percent ?? 0))),
        transferredBytes: progress.transferred ?? 0,
        totalBytes: progress.total ?? 0,
        error: null,
      });
    });

    autoUpdater.on('update-downloaded', (info) => {
      const version = typeof info?.version === 'string' ? info.version : this.state.availableVersion;
      this.updateState({
        status: 'downloaded',
        availableVersion: version,
        releaseNotes: normalizeReleaseNotes(info?.releaseNotes) ?? this.state.releaseNotes,
        progressPercent: 100,
        error: null,
        lastCheckedAt: this.state.lastCheckedAt ?? new Date().toISOString(),
      });
    });

    autoUpdater.on('error', (err) => {
      if (!this.options.isPackaged) return;
      this.updateState({
        status: 'error',
        error: formatUpdaterError(err),
        lastCheckedAt: new Date().toISOString(),
      });
    });
  }

  getState(): AppUpdateState {
    return { ...this.state };
  }

  subscribe(listener: (state: AppUpdateState) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  scheduleInitialCheck(): void {
    if (!this.options.isPackaged) return;
    if (this.initialTimer) clearTimeout(this.initialTimer);
    this.initialTimer = setTimeout(() => {
      this.initialTimer = null;
      void this.checkForUpdates();
    }, 1500);
  }

  dispose(): void {
    if (this.initialTimer) {
      clearTimeout(this.initialTimer);
      this.initialTimer = null;
    }
  }

  async checkForUpdates(): Promise<AppUpdateState> {
    if (!this.options.isPackaged) {
      return this.getState();
    }
    if (this.state.status === 'checking' || this.state.status === 'downloading') {
      return this.getState();
    }
    if (this.useWinCustomUpdater) {
      const fetcher: WindowsFetcher = this.options.fetcher ?? ((url, init) => fetch(url, init));
      this.updateState({ status: 'checking', error: null });
      try {
        const manifest = await fetchWindowsManifest({ channel: this.state.channel, fetcher });
        if (compareSemver(manifest.version, this.options.currentVersion) > 0) {
          this.winManifest = manifest;
          this.winSetupPath = null;
          this.updateState({
            status: 'available',
            availableVersion: manifest.version,
            releaseNotes: manifest.releaseNotes ?? null,
            releaseUrl: `${DEFAULT_RELEASES_URL}/tag/v${manifest.version.replace(/^v/i, '')}`,
            progressPercent: 0,
            transferredBytes: 0,
            totalBytes: manifest.setupSize,
            error: null,
            lastCheckedAt: new Date().toISOString(),
          });
        } else {
          this.winManifest = null;
          this.updateState({
            status: 'not-available',
            availableVersion: null,
            releaseNotes: null,
            progressPercent: 0,
            transferredBytes: 0,
            totalBytes: 0,
            error: null,
            lastCheckedAt: new Date().toISOString(),
          });
        }
      } catch (err) {
        this.updateState({
          status: 'error',
          error: formatUpdaterError(err),
          lastCheckedAt: new Date().toISOString(),
        });
      }
      return this.getState();
    }

    try {
      await autoUpdater.checkForUpdates();
    } catch (err) {
      this.updateState({
        status: 'error',
        error: formatUpdaterError(err),
        lastCheckedAt: new Date().toISOString(),
      });
    }
    return this.getState();
  }

  async downloadUpdate(): Promise<AppUpdateState> {
    if (!this.options.isPackaged || !this.state.canInstall) {
      return this.getState();
    }
    if (this.useWinCustomUpdater) {
      if (!this.winManifest) {
        return this.getState();
      }
      const fetcher: WindowsFetcher = this.options.fetcher ?? ((url, init) => fetch(url, init));
      const tempDir = path.join(os.tmpdir(), 'retrorb-updates');
      try {
        this.updateState({ status: 'downloading', progressPercent: 0, error: null });
        const { setupPath } = await downloadWindowsUpdateSetup(
          this.winManifest,
          tempDir,
          fetcher,
          (p: { percent: number; transferredBytes: number; totalBytes: number }) => {
            this.updateState({
              status: 'downloading',
              progressPercent: p.percent,
              transferredBytes: p.transferredBytes,
              totalBytes: p.totalBytes,
              error: null,
            });
          },
        );
        this.winSetupPath = setupPath;
        this.updateState({
          status: 'downloaded',
          progressPercent: 100,
          error: null,
          lastCheckedAt: this.state.lastCheckedAt ?? new Date().toISOString(),
        });
      } catch (err) {
        this.updateState({
          status: 'error',
          error: formatUpdaterError(err),
        });
      }
      return this.getState();
    }

    try {
      this.updateState({ status: 'downloading', progressPercent: 0, error: null });
      await autoUpdater.downloadUpdate();
    } catch (err) {
      this.updateState({
        status: 'error',
        error: formatUpdaterError(err),
      });
    }
    return this.getState();
  }

  setChannel(channel: UpdateChannel): AppUpdateState {
    if (!this.useWinCustomUpdater) {
      autoUpdater.allowPrerelease = channel === 'beta';
    }
    this.saveChannel(channel);
    this.updateState({ channel });
    return this.getState();
  }

  async installUpdate(): Promise<InstallUpdateResult> {
    if (this.installing || this.state.status !== 'downloaded' || !this.state.canInstall) {
      return { ok: false, reason: 'not_ready' };
    }
    if (this.options.hasActiveDownloads()) {
      return { ok: false, reason: 'downloads_active' };
    }
    if (await this.options.isGameRunning()) {
      return { ok: false, reason: 'game_running' };
    }

    this.installing = true;
    try {
      await this.options.stopSidecar();
      if (this.useWinCustomUpdater) {
        if (!this.winManifest || !this.winSetupPath) {
          this.installing = false;
          return { ok: false, reason: 'not_ready' };
        }
        spawnWindowsUpdaterAndQuit({
          setupPath: this.winSetupPath,
          installDir: this.options.installDir ?? path.dirname(process.execPath),
          version: this.winManifest.version,
          waitPid: process.pid,
          quitApp: this.options.quitApp ?? (() => process.exit(0)),
        });
        return { ok: true };
      }
      autoUpdater.quitAndInstall(false, true);
      return { ok: true };
    } catch {
      this.installing = false;
      return { ok: false, reason: 'not_ready' };
    }
  }
}
