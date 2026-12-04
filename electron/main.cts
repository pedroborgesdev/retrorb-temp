import { app, BrowserWindow, ipcMain, net, shell } from 'electron';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { DownloadManager } from './download-manager.cjs';

const development = process.argv.includes('--dev');
const entry = development ? 'http://127.0.0.1:5173/' : pathToFileURL(path.join(__dirname, '../dist/index.html')).href;
let window: BrowserWindow | null = null;
let downloads: DownloadManager | null = null;
let finishingDownloads = false;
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
  const port = process.env.API_PORT || '5000';
  const query = new URLSearchParams({
    source: request.source, url: request.gameUrl, file: String(request.fileIndex), filename: request.filename,
  });
  return `http://127.0.0.1:${port}/api/download?${query}`;
}
function createWindow() {
  window = new BrowserWindow({
    title: 'Retromancy', width: 1366, height: 850, minWidth: 860, minHeight: 600,
    frame: false, backgroundColor: '#111113', show: false,
    icon: path.join(icons, process.platform === 'win32' ? 'retrorb.ico' : 'retrorb-512.png'),
    webPreferences: { preload: path.join(__dirname, 'preload.cjs'), contextIsolation: true, nodeIntegration: false, sandbox: true },
  });
  window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  window.webContents.on('will-navigate', (event, url) => { if (!trusted(url)) event.preventDefault(); });
  window.webContents.session.setPermissionRequestHandler((_webContents, _permission, callback) => callback(false));
  window.once('ready-to-show', () => window?.show());
  window.on('closed', () => { window = null; });
  void window.loadURL(entry);
}

app.whenReady().then(() => {
  if (process.platform === 'darwin') app.dock?.setIcon(path.join(icons, 'retrorb-512.png'));
  downloads = new DownloadManager({
    root: path.join(app.getAppPath(), 'ROMS'),
    endpoint: downloadEndpoint,
    fetcher: (url: string, init: { signal: AbortSignal; headers?: Record<string, string> }) => net.fetch(url, init),
  });
  downloads.subscribe((task: unknown) => {
    if (window && !window.isDestroyed()) window.webContents.send('download:changed', task);
  });
  ipcMain.on('window:action', (event, action: unknown) => {
    if (!trustedSender(event) || !window) return;
    if (action === 'minimize') window.minimize();
    if (action === 'maximize') { if (window.isMaximized()) window.unmaximize(); else window.maximize(); }
    if (action === 'close') window.close();
  });
  ipcMain.handle('external:open', async (event, value: unknown) => {
    if (!trustedSender(event) || typeof value !== 'string') throw new Error('Ação indisponível.');
    if (/[\x00-\x20\\]/.test(value)) throw new Error('URL inválida.');
    const url = new URL(value);
    if (url.protocol !== 'https:' || url.username || url.password) throw new Error('URL inválida.');
    await shell.openExternal(url.href);
  });
  ipcMain.handle('shell:open-local', async (event, value: unknown) => {
    if (!trustedSender(event) || typeof value !== 'string' || !value.trim() || value.includes('\x00')) {
      throw new Error('Caminho inválido.');
    }
    const romsRoot = path.resolve(app.getAppPath(), 'ROMS');
    const target = path.resolve(value);
    const withinRoot = (root: string, candidate: string) =>
      candidate === root || candidate.startsWith(root + path.sep);
    const isInsideRoms = (candidate: string) => {
      if (!withinRoot(romsRoot, candidate)) return false;
      if (!fs.existsSync(romsRoot) || !fs.existsSync(candidate)) return true;
      try {
        return withinRoot(fs.realpathSync(romsRoot), fs.realpathSync(candidate));
      } catch {
        return false;
      }
    };
    if (!isInsideRoms(target)) throw new Error('Caminho inválido.');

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
    if (fs.existsSync(parent) && isInsideRoms(parent)) {
      const err = await shell.openPath(parent);
      if (err) throw new Error(err);
      return;
    }
    throw new Error('Arquivo ou pasta não encontrado no disco.');
  });
  ipcMain.handle('download:start', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || !validDownloadRequest(value)) throw new Error('Pedido de download inválido.');
    const { captchaApiKey, ...request } = value;
    const headers = captchaApiKey ? { 'X-Captcha-API-Key': captchaApiKey } : {};
    return downloads.start(request, headers);
  });
  ipcMain.handle('download:cancel', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || typeof value !== 'string' || value.length > 100) throw new Error('Download inválido.');
    return downloads.cancel(value);
  });
  ipcMain.handle('download:retry', async (event, value: unknown) => {
    if (!trustedSender(event) || !downloads || typeof value !== 'string' || value.length > 100) throw new Error('Download inválido.');
    return downloads.retry(value);
  });
  ipcMain.handle('download:list', async (event) => {
    if (!trustedSender(event) || !downloads) throw new Error('Ação indisponível.');
    return downloads.list();
  });
  createWindow();
  app.on('activate', () => { if (!BrowserWindow.getAllWindows().length) createWindow(); });
});
app.on('before-quit', (event) => {
  if (!downloads || finishingDownloads) return;
  event.preventDefault();
  finishingDownloads = true;
  void downloads.abortAll().finally(() => app.quit());
});
app.on('window-all-closed', () => { if (process.platform !== 'darwin') app.quit(); });
