import { safeUrl } from '../lib/format';
import { useLibrary } from '../store/useLibrary';
import type { DownloadRequest, DownloadTask } from '../types/contracts';

type DesktopDownloadRequest = DownloadRequest & { captchaApiKey?: string };

export type WindowAction = 'minimize' | 'maximize' | 'close';
declare global {
  interface Window {
    desktop?: {
      windowAction: (action: WindowAction) => void;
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
  windowAction: (action: WindowAction) => window.desktop?.windowAction(action),
  openLocalPath(targetPath: string) {
    if (!window.desktop?.openLocalPath) throw new Error('Abertura local disponível apenas no aplicativo desktop.');
    return window.desktop.openLocalPath(targetPath);
  },
  startDownload(request: DownloadRequest) {
    if (!window.desktop) throw new Error('Downloads locais só estão disponíveis no aplicativo.');
    const captchaApiKey = useLibrary.getState().preferences.captchaApiKey.trim();
    return window.desktop.downloadStart(captchaApiKey ? { ...request, captchaApiKey } : request);
  },
  cancelDownload(id: string) {
    if (!window.desktop) throw new Error('Downloads locais só estão disponíveis no aplicativo.');
    return window.desktop.downloadCancel(id);
  },
  retryDownload(id: string) {
    if (!window.desktop?.downloadRetry) throw new Error('Downloads locais só estão disponíveis no aplicativo.');
    return window.desktop.downloadRetry(id);
  },
  listDownloads() { return window.desktop?.downloadList() ?? Promise.resolve([]); },
  onDownloadChanged(callback: (task: DownloadTask) => void) {
    return window.desktop?.onDownloadChanged(callback) ?? (() => {});
  },
  async openExternal(url: string) {
    const safe = safeUrl(url);
    if (!safe) throw new Error('Este link não está disponível.');
    if (window.desktop) return window.desktop.openExternal(safe);
    const link = document.createElement('a');
    link.href = safe;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.click();
  },
};
