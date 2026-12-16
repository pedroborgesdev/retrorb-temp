import { app, BrowserWindow, ipcMain, net, shell } from 'electron';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { ApiSidecar } from './api-sidecar.cjs';
import { DownloadManager } from './download-manager.cjs';
import { ensureRetrorbDirectories, isWithinAllowedDirs, resolveRetrorbPaths } from './paths.cjs';
import { AppUpdaterManager, type UpdateChannel } from './updater.cjs';
import { computeConsoleZoomFactor } from './window-scale.cjs';

type RetrorbPaths = ReturnType<typeof resolveRetrorbPaths>;

const development = process.argv.includes('--dev');

if (app.isPackaged) {
  const appDataDir = app.getPath('appData');
  const lowerProfile = path.join(appDataDir, 'retrorb');
  const legacyProfile = path.join(appDataDir, 'RetroOrb');
  if (fs.existsSync(lowerProfile)) {
    app.setPath('userData', lowerProfile);
  } else if (fs.existsSync(legacyProfile)) {
    app.setPath('userData', legacyProfile);
  } else {
    app.setPath('userData', lowerProfile);
  }
}
app.setName('Retrorb');
if (process.platform === 'win32') {
  app.setAppUserModelId('com.retrorb.app');
}
const entry = development ? 'http://127.0.0.1:5173/' : pathToFileURL(path.join(__dirname, '../dist/index.html')).href;
let window: BrowserWindow | null = null;
let downloads: DownloadManager | null = null;
let sidecar: ApiSidecar | null = null;
let updater: AppUpdaterManager | null = null;
let retrorbPaths: RetrorbPaths | null = null;
let activeApiPort = process.env.API_PORT || '5000';
let userScaleFactor = 1;
let applyActiveWindowZoom: ((force?: boolean) => void) | null = null;
let finishingQuit = false;
const icons = path.join(__dirname, development ? '../public/icons' : '../dist/icons');

function trusted(url: string) { return url.split('#')[0].split('?')[0] === entry; }
function trustedSender(event: Electron.IpcMainEvent | Electron.IpcMainInvokeEvent) {
  return Boolean(window && event.sender === window.webContents && trusted(event.senderFrame?.url ?? ''));
}
const VALID_SOURCE_ID = /^[a-z0-9][a-z0-9_-]{0,31}$/;

function validPathSegment(value: unknown, maxLen: number): boolean {
  if (typeof value !== 'string') return false;
  const trimmed = value.trim();
  if (!trimmed || trimmed.length > maxLen || trimmed === '.' || trimmed === '..') return false;
  return !/[<>:"/\\|?*\x00-\x1f\x7f]/.test(trimmed);
}
function validDownloadRequest(value: unknown): value is {
  source: string; gameUrl: string; fileIndex: number;
  title: string; icon: string | null; filename: string; size: string | null;
  consoleName?: string | null; romCode?: string | null;
  captchaApiKey?: string;
} {
  if (!value || typeof value !== 'object') return false;
  const item = value as Record<string, unknown>;
  return typeof item.source === 'string' && VALID_SOURCE_ID.test(item.source)
    && typeof item.gameUrl === 'string' && item.gameUrl.length <= 2048 && item.gameUrl.startsWith('https://')
    && Number.isInteger(item.fileIndex) && Number(item.fileIndex) >= 0 && Number(item.fileIndex) <= 1000
    && typeof item.title === 'string' && item.title.length <= 500
    && (item.icon === null || typeof item.icon === 'string')
    && typeof item.filename === 'string' && item.filename.length <= 500
    && (item.size === null || typeof item.size === 'string')
    && (item.consoleName === undefined || item.consoleName === null || validPathSegment(item.consoleName, 180))
    && (item.romCode === undefined || item.romCode === null || validPathSegment(item.romCode, 240))
    && (item.captchaApiKey === undefined || (typeof item.captchaApiKey === 'string' && item.captchaApiKey.length <= 4096));
}
function downloadEndpoint(request: { source: string; gameUrl: string; fileIndex: number; filename: string }) {
  const query = new URLSearchParams({
    source: request.source, url: request.gameUrl, file: String(request.fileIndex), filename: request.filename,
  });
  return `http://127.0.0.1:${activeApiPort}/api/download?${query}`;
}
function createWindow() {
  window = new BrowserWindow({
    title: 'Retrorb', width: 1366, height: 850, minWidth: 860, minHeight: 600,
    frame: false, backgroundColor: '#111113', show: false,
    icon: path.join(icons, process.platform === 'win32' ? 'retrorb.ico' : 'retrorb-512.png'),
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      additionalArguments: [`--retrorb-api-port=${activeApiPort}`],
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      backgroundThrottling: true,
      spellcheck: false,
    },
  });
  let lastZoomFactor = 1;
  let resizeTimer: ReturnType<typeof setTimeout> | null = null;
  const applyWindowZoom = (force = false) => {
    if (!window || window.isDestroyed()) return;
    const [contentWidth, contentHeight] = window.getContentSize();
    const next = computeConsoleZoomFactor(contentWidth, contentHeight, userScaleFactor);
    if (force || Math.abs(next - lastZoomFactor) >= 0.005) {
      lastZoomFactor = next;
      window.webContents.setZoomFactor(next);
    }
  };
  applyActiveWindowZoom = applyWindowZoom;
  const scheduleWindowZoom = () => {
    if (resizeTimer) clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => {
      resizeTimer = null;
      applyWindowZoom();
    }, 35);
  };

  window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  window.webContents.on('will-navigate', (event, url) => { if (!trusted(url)) event.preventDefault(); });
  window.webContents.session.setPermissionRequestHandler((_webContents, _permission, callback) => callback(false));
  window.webContents.on('did-finish-load', () => applyWindowZoom(true));
  window.once('ready-to-show', () => {
    applyWindowZoom(true);
    window?.show();
  });
  window.on('resize', scheduleWindowZoom);
  window.on('maximize', () => applyWindowZoom());
  window.on('unmaximize', () => applyWindowZoom());
  window.on('enter-full-screen', () => {
    applyWindowZoom();
    window?.webContents.send('window:fullscreen-changed', true);
  });
  window.on('leave-full-screen', () => {
    applyWindowZoom();
    window?.webContents.send('window:fullscreen-changed', false);
  });
  window.on('closed', () => {
    if (resizeTimer) {
      clearTimeout(resizeTimer);
      resizeTimer = null;
    }
    applyActiveWindowZoom = null;
    window = null;
  });
  void window.loadURL(entry);
}

app.commandLine.appendSwitch('disk-cache-size', String(64 * 1024 * 1024));
app.commandLine.appendSwitch(
  'disable-features',
  'Translate,MediaRouter,AutofillServerCommunication,HardwareMediaKeyHandling',
);

app.whenReady().then(async () => {
  const paths = resolveRetrorbPaths({
    appDataDir: app.getPath('appData'),
    appPath: app.getAppPath(),
    resourcesPath: process.resourcesPath,
    isPackaged: app.isPackaged,
  });
  retrorbPaths = paths;
  ensureRetrorbDirectories(paths);

  if (app.isPackaged || process.env.RETRORB_MANAGED_API === '1') {
    sidecar = new ApiSidecar({ paths, port: activeApiPort });
    await sidecar.start();
    activeApiPort = sidecar.getPort();
  }

  downloads = new DownloadManager({
    root: paths.romsDir,
    endpoint: downloadEndpoint,
    fetcher: (url: string, init: { signal: AbortSignal; headers?: Record<string, string> }) => net.fetch(url, init),
  });
  downloads.subscribe((task: unknown) => {
    if (window && !window.isDestroyed()) window.webContents.send('download:changed', task);
  });

  updater = new AppUpdaterManager({
    dataDir: paths.dataDir,
    currentVersion: app.getVersion(),
    isPackaged: app.isPackaged,
    hasActiveDownloads: () =>
      Boolean(downloads?.list().some((t) => t.status === 'queued' || t.status === 'downloading')),
    isGameRunning: async () => (sidecar ? sidecar.isGameRunning() : false),
    stopSidecar: async () => {
      if (sidecar) await sidecar.stop();
    },
    fetcher: (url: string, init?: { headers?: Record<string, string>; signal?: AbortSignal }) => net.fetch(url, init),
    quitApp: () => app.quit(),
  });
  updater.subscribe((state) => {
    if (window && !window.isDestroyed()) window.webContents.send('updater:changed', state);
  });

  ipcMain.on('window:action', (event, action: unknown) => {
    if (!trustedSender(event) || !window) return;
    if (action === 'minimize') window.minimize();
    if (action === 'maximize') { if (window.isMaximized()) window.unmaximize(); else window.maximize(); }
    if (action === 'close') window.close();
  });
  ipcMain.handle('window:is-fullscreen', (event) => {
    if (!trustedSender(event) || !window) throw new Error('Action unavailable.');
    return window.isFullScreen();
  });
  ipcMain.on('window:set-scale', (event, rawFactor: unknown) => {
    if (!trustedSender(event) || typeof rawFactor !== 'number' || !Number.isFinite(rawFactor)) return;
    userScaleFactor = Math.min(1.5, Math.max(0.75, Math.round(rawFactor * 100) / 100));
    applyActiveWindowZoom?.(true);
  });
  ipcMain.handle('app:paths', (event) => {
    if (!trustedSender(event) || !retrorbPaths) throw new Error('Action unavailable.');
    return {
      dataDir: retrorbPaths.dataDir,
      romsDir: retrorbPaths.romsDir,
      emulatorsDir: retrorbPaths.emulatorsDir,
      pluginsDir: retrorbPaths.pluginsDir,
      logsDir: retrorbPaths.logsDir,
    };
  });
  ipcMain.handle('updater:get-state', (event) => {
    if (!trustedSender(event) || !updater) throw new Error('Action unavailable.');
    return updater.getState();
  });
  ipcMain.handle('updater:check', async (event) => {
    if (!trustedSender(event) || !updater) throw new Error('Action unavailable.');
    return updater.checkForUpdates();
  });
  ipcMain.handle('updater:download', async (event) => {
    if (!trustedSender(event) || !updater) throw new Error('Action unavailable.');
    return updater.downloadUpdate();
  });
  ipcMain.handle('updater:install', async (event) => {
    if (!trustedSender(event) || !updater) throw new Error('Action unavailable.');
    return updater.installUpdate();
  });
  ipcMain.handle('updater:set-channel', (event, channel: unknown) => {
    if (!trustedSender(event) || !updater) throw new Error('Action unavailable.');
    if (channel !== 'stable' && channel !== 'beta') throw new Error('Invalid channel.');
    return updater.setChannel(channel as UpdateChannel);
  });
  ipcMain.handle('external:open', async (event, value: unknown) => {
    if (!trustedSender(event) || typeof value !== 'string') throw new Error('Action unavailable.');
    if (/[\x00-\x20\\]/.test(value)) throw new Error('Invalid URL.');
    const url = new URL(value);
    if (url.protocol !== 'https:' || url.username || url.password) throw new Error('Invalid URL.');
    await shell.openExternal(url.href);
  });
  ipcMain.handle('shell:open-local', async (event, value: unknown) => {
    if (!trustedSender(event) || !retrorbPaths || typeof value !== 'string' || !value.trim() || value.includes('\x00')) {
      throw new Error('Invalid path.');
    }
    const allowedRoots = [
      retrorbPaths.dataDir,
      retrorbPaths.romsDir,
      retrorbPaths.emulatorsDir,
      retrorbPaths.pluginsDir,
    ];
    const target = path.resolve(value);
    if (!isWithinAllowedDirs(target, allowedRoots)) throw new Error('Invalid path.');

    if (fs.existsSync(target)) {
      if (fs.statSync(target).isDirectory()) {
        const err = await shell.openPath(target);
        if (err) throw new Error(err);
        return;
      }
      shell.showItemInFolder(target);
      return;
    }

    const parent = path.dirname(target);
    if (fs.existsSync(parent) && isWithinAllowedDirs(parent, allowedRoots)) {
      const err = await shell.openPath(parent);
      if (err) throw new Error(err);
      return;
    }
    throw new Error('File or folder not found on disk.');
  });
  ipcMain.handle('download:start', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || !validDownloadRequest(value)) throw new Error('Invalid download request.');
    const { captchaApiKey, ...request } = value;
    const headers = captchaApiKey ? { 'X-Captcha-API-Key': captchaApiKey } : {};
    return downloads.start(request, headers);
  });
  ipcMain.handle('download:cancel', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || typeof value !== 'string' || value.length > 100) throw new Error('Invalid download.');
    return downloads.cancel(value);
  });
  ipcMain.handle('download:retry', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || typeof value !== 'string' || value.length > 100) throw new Error('Invalid download.');
    return downloads.retry(value);
  });
  ipcMain.handle('download:list', async (event) => {
    if (!trustedSender(event) || !downloads) throw new Error('Action unavailable.');
    return downloads.list();
  });
  createWindow();
  updater.scheduleInitialCheck();
  app.on('activate', () => { if (!BrowserWindow.getAllWindows().length) createWindow(); });
});
app.on('before-quit', (event) => {
  updater?.dispose();
  if ((!downloads && !sidecar) || finishingQuit) return;
  event.preventDefault();
  finishingQuit = true;
  void Promise.allSettled([
    downloads ? downloads.abortAll() : Promise.resolve(),
    sidecar ? sidecar.stop() : Promise.resolve(),
  ]).finally(() => app.quit());
});
app.on('window-all-closed', () => { app.quit(); });
