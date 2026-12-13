import { contextBridge, ipcRenderer } from 'electron';

const apiPortArg = process.argv.find((arg) => arg.startsWith('--retrorb-api-port='));
const apiPort = apiPortArg ? apiPortArg.slice('--retrorb-api-port='.length) : '5000';

contextBridge.exposeInMainWorld('desktop', {
  apiPort,
  windowAction: (action: 'minimize' | 'maximize' | 'close') => ipcRenderer.send('window:action', action),
  isFullscreen: () => ipcRenderer.invoke('window:is-fullscreen'),
  onFullscreenChanged: (callback: (fullscreen: boolean) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, fullscreen: boolean) => callback(fullscreen);
    ipcRenderer.on('window:fullscreen-changed', listener);
    return () => ipcRenderer.off('window:fullscreen-changed', listener);
  },
  setScaleFactor: (factor: number) => ipcRenderer.send('window:set-scale', factor),
  getAppPaths: () => ipcRenderer.invoke('app:paths'),
  updaterGetState: () => ipcRenderer.invoke('updater:get-state'),
  updaterCheck: () => ipcRenderer.invoke('updater:check'),
  updaterDownload: () => ipcRenderer.invoke('updater:download'),
  updaterInstall: () => ipcRenderer.invoke('updater:install'),
  updaterSetChannel: (channel: 'stable' | 'beta') => ipcRenderer.invoke('updater:set-channel', channel),
  onUpdaterChanged: (callback: (state: unknown) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, state: unknown) => callback(state);
    ipcRenderer.on('updater:changed', listener);
    return () => ipcRenderer.off('updater:changed', listener);
  },
  openExternal: (url: string) => ipcRenderer.invoke('external:open', url),
  openLocalPath: (targetPath: string) => ipcRenderer.invoke('shell:open-local', targetPath),
  downloadStart: (request: unknown) => ipcRenderer.invoke('download:start', request),
  downloadCancel: (id: string) => ipcRenderer.invoke('download:cancel', id),
  downloadRetry: (id: string) => ipcRenderer.invoke('download:retry', id),
  downloadList: () => ipcRenderer.invoke('download:list'),
  onDownloadChanged: (callback: (task: unknown) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, task: unknown) => callback(task);
    ipcRenderer.on('download:changed', listener);
    return () => ipcRenderer.off('download:changed', listener);
  },
});
