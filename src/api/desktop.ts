import { safeUrl } from '../lib/format';
import { tCore } from '../i18n/core';
import { useLibrary } from '../store/useLibrary';
import type { DownloadRequest, DownloadTask } from '../types/contracts';

type DesktopDownloadRequest = DownloadRequest & { captchaApiKey?: string };

export type WindowAction = 'minimize' | 'maximize' | 'close';

export interface DesktopAppPaths {
  dataDir: string;
  romsDir: string;
  emulatorsDir: string;
  pluginsDir: string;
  logsDir?: string;
}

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

export interface AppUpdateInstallResult {
  ok: boolean;
  reason?: 'game_running' | 'downloads_active' | 'not_ready';
}

declare global {
  interface Window {
    desktop?: {
      apiPort?: string;
      windowAction: (action: WindowAction) => void;
      isFullscreen?: () => Promise<boolean>;
      onFullscreenChanged?: (callback: (fullscreen: boolean) => void) => () => void;
      setScaleFactor?: (factor: number) => void;
      getAppPaths?: () => Promise<DesktopAppPaths>;
      updaterGetState?: () => Promise<AppUpdateState>;
      updaterCheck?: () => Promise<AppUpdateState>;
      updaterDownload?: () => Promise<AppUpdateState>;
      updaterInstall?: () => Promise<AppUpdateInstallResult>;
      updaterSetChannel?: (channel: UpdateChannel) => Promise<AppUpdateState>;
      onUpdaterChanged?: (callback: (state: AppUpdateState) => void) => () => void;
      openExternal: (url: string) => Promise<void>;
      openLocalPath?: (targetPath: string) => Promise<void>;
      downloadStart: (request: DesktopDownloadRequest) => Promise<DownloadTask>;
      downloadCancel: (id: string) => Promise<DownloadTask>;
      downloadRetry?: (id: string) => Promise<DownloadTask>;
      downloadList: () => Promise<DownloadTask[]>;
      onDownloadChanged: (callback: (task: DownloadTask) => void) => () => void;
    };
  }
}

export const desktopApi = {
  get available() { return typeof window !== 'undefined' && Boolean(window.desktop); },
  get canOpenLocalPath() { return typeof window !== 'undefined' && Boolean(window.desktop?.openLocalPath); },
  get canCheckUpdates() { return typeof window !== 'undefined' && Boolean(window.desktop?.updaterGetState); },
  windowAction: (action: WindowAction) => window.desktop?.windowAction(action),
  isFullscreen: (): Promise<boolean> => window.desktop?.isFullscreen?.() ?? Promise.resolve(false),
  onFullscreenChanged: (callback: (fullscreen: boolean) => void) => window.desktop?.onFullscreenChanged?.(callback) ?? (() => {}),
  setScaleFactor: (factor: number) => window.desktop?.setScaleFactor?.(factor),
  getAppPaths(): Promise<DesktopAppPaths | null> {
    if (!window.desktop?.getAppPaths) return Promise.resolve(null);
    return window.desktop.getAppPaths();
  },
  updaterGetState(): Promise<AppUpdateState | null> {
    if (!window.desktop?.updaterGetState) return Promise.resolve(null);
    return window.desktop.updaterGetState();
  },
  updaterCheck(): Promise<AppUpdateState | null> {
    if (!window.desktop?.updaterCheck) return Promise.resolve(null);
    return window.desktop.updaterCheck();
  },
  updaterDownload(): Promise<AppUpdateState | null> {
    if (!window.desktop?.updaterDownload) return Promise.resolve(null);
    return window.desktop.updaterDownload();
  },
  updaterInstall(): Promise<AppUpdateInstallResult> {
    if (!window.desktop?.updaterInstall) return Promise.resolve({ ok: false, reason: 'not_ready' });
    return window.desktop.updaterInstall();
  },
  updaterSetChannel(channel: UpdateChannel): Promise<AppUpdateState | null> {
    if (!window.desktop?.updaterSetChannel) return Promise.resolve(null);
    return window.desktop.updaterSetChannel(channel);
  },
  onUpdaterChanged(callback: (state: AppUpdateState) => void) {
    return window.desktop?.onUpdaterChanged?.(callback) ?? (() => {});
  },
  openLocalPath(targetPath: string) {
    if (!window.desktop?.openLocalPath) throw new Error(tCore('desktop.openLocalOnly'));
    return window.desktop.openLocalPath(targetPath);
  },
  startDownload(request: DownloadRequest) {
    if (!window.desktop) throw new Error(tCore('desktop.localDownloadsOnly'));
    const captchaApiKey = useLibrary.getState().preferences.captchaApiKey.trim();
    return window.desktop.downloadStart(captchaApiKey ? { ...request, captchaApiKey } : request);
  },
  cancelDownload(id: string) {
    if (!window.desktop) throw new Error(tCore('desktop.localDownloadsOnly'));
    return window.desktop.downloadCancel(id);
  },
  retryDownload(id: string) {
    if (!window.desktop?.downloadRetry) throw new Error(tCore('desktop.localDownloadsOnly'));
    return window.desktop.downloadRetry(id);
  },
  listDownloads() { return window.desktop?.downloadList() ?? Promise.resolve([]); },
  onDownloadChanged(callback: (task: DownloadTask) => void) {
    return window.desktop?.onDownloadChanged(callback) ?? (() => {});
  },
  async openExternal(url: string) {
    const safe = safeUrl(url);
    if (!safe) throw new Error(tCore('desktop.linkUnavailable'));
    if (window.desktop) return window.desktop.openExternal(safe);
    const link = document.createElement('a');
    link.href = safe;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.click();
  },
};
