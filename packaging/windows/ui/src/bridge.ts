import type { SetupLang } from './i18n';

export type SetupMode = 'install' | 'update' | 'uninstall';

export interface SetupContext {
  mode: SetupMode;
  locale: SetupLang;
  version: string;
  payloadSize: number;
  hasPayload: boolean;
  defaultInstallDir: string;
  existingInstallDir: string;
  existingVersion: string;
  targetDir: string;
}

export interface SetupEventPayload {
  type: 'progress' | 'done' | 'error';
  stage?: string;
  percent?: number;
  filesDone?: number;
  filesTotal?: number;
  version?: string;
  installDir?: string;
  message?: string;
}

declare global {
  interface Window {
    setupGetContext?: () => Promise<SetupContext>;
    setupPickFolder?: (initialPath: string) => Promise<string>;
    setupStartInstall?: (opts: {
      installDir: string;
      desktopShortcut: boolean;
      startMenuShortcut: boolean;
    }) => Promise<void>;
    setupStartUpdate?: () => Promise<void>;
    setupStartUninstall?: (opts: { removeUserData: boolean }) => Promise<void>;
    setupFinish?: (opts: { launchApp: boolean }) => Promise<void>;
    setupWindowDrag?: () => Promise<void>;
    setupWindowMinimize?: () => Promise<void>;
    setupWindowClose?: () => Promise<void>;
    setupWindowReady?: () => Promise<void>;
    __setupEvent?: (payload: SetupEventPayload) => void;
  }
}

type EventListener = (payload: SetupEventPayload) => void;
const listeners = new Set<EventListener>();

if (typeof window !== 'undefined') {
  window.__setupEvent = (payload: SetupEventPayload) => {
    for (const listener of listeners) {
      listener(payload);
    }
  };
}

export function subscribeSetupEvents(listener: EventListener): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

const isNativeBridge = (): boolean => typeof window !== 'undefined' && typeof window.setupGetContext === 'function';

function emitMock(payload: SetupEventPayload): void {
  window.__setupEvent?.(payload);
}

export async function getSetupContext(): Promise<SetupContext> {
  if (isNativeBridge()) {
    return window.setupGetContext!();
  }
  const params = new URLSearchParams(window.location.search);
  const modeParam = params.get('mode');
  const mode: SetupMode = modeParam === 'update' || modeParam === 'uninstall' ? modeParam : 'install';
  const rawLang = navigator.language.toLowerCase();
  const locale: SetupLang = rawLang.startsWith('pt')
    ? 'pt-BR'
    : rawLang.startsWith('es')
      ? 'es'
      : rawLang.startsWith('de')
        ? 'de'
        : 'en';
  return {
    mode,
    locale,
    version: '0.1.3',
    payloadSize: 112 * 1024 * 1024,
    hasPayload: true,
    defaultInstallDir: 'C:\\Users\\pedro\\AppData\\Local\\Programs\\Retrorb',
    existingInstallDir: '',
    existingVersion: '',
    targetDir: 'C:\\Users\\pedro\\AppData\\Local\\Programs\\Retrorb',
  };
}

export async function pickInstallFolder(initialPath: string): Promise<string> {
  if (isNativeBridge() && window.setupPickFolder) {
    return window.setupPickFolder(initialPath);
  }
  return initialPath;
}

export async function startInstall(opts: {
  installDir: string;
  desktopShortcut: boolean;
  startMenuShortcut: boolean;
}): Promise<void> {
  if (isNativeBridge() && window.setupStartInstall) {
    return window.setupStartInstall(opts);
  }
  emitMock({ type: 'progress', stage: 'closing', percent: 6 });
  await new Promise((r) => setTimeout(r, 200));
  for (let f = 1; f <= 5; f += 1) {
    emitMock({
      type: 'progress',
      stage: 'extracting',
      percent: 10 + f * 16,
      filesDone: f * 20,
      filesTotal: 100,
    });
    await new Promise((r) => setTimeout(r, 200));
  }
  emitMock({ type: 'progress', stage: 'finalizing', percent: 95 });
  await new Promise((r) => setTimeout(r, 220));
  emitMock({ type: 'done', percent: 100, version: '0.1.3', installDir: opts.installDir });
}

export async function startUpdate(): Promise<void> {
  if (isNativeBridge() && window.setupStartUpdate) {
    return window.setupStartUpdate();
  }
  emitMock({ type: 'progress', stage: 'waiting_app', percent: 10 });
  await new Promise((r) => setTimeout(r, 250));
  for (let f = 1; f <= 4; f += 1) {
    emitMock({
      type: 'progress',
      stage: 'extracting',
      percent: 15 + f * 19,
      filesDone: f * 25,
      filesTotal: 100,
    });
    await new Promise((r) => setTimeout(r, 220));
  }
  emitMock({ type: 'progress', stage: 'finalizing', percent: 96 });
  await new Promise((r) => setTimeout(r, 200));
  emitMock({ type: 'done', percent: 100, version: '0.1.3' });
}

export async function startUninstall(opts: { removeUserData: boolean }): Promise<void> {
  if (isNativeBridge() && window.setupStartUninstall) {
    return window.setupStartUninstall(opts);
  }
  emitMock({ type: 'progress', stage: 'closing', percent: 20 });
  await new Promise((r) => setTimeout(r, 300));
  emitMock({ type: 'progress', stage: 'removing', percent: 70 });
  await new Promise((r) => setTimeout(r, 400));
  emitMock({ type: 'done', percent: 100 });
}

export async function finishSetup(opts: { launchApp: boolean }): Promise<void> {
  if (isNativeBridge() && window.setupFinish) {
    return window.setupFinish(opts);
  }
}

export function beginWindowDrag(): void {
  void window.setupWindowDrag?.();
}

export function minimizeSetupWindow(): void {
  void window.setupWindowMinimize?.();
}

export function closeSetupWindow(): void {
  void window.setupWindowClose?.();
}

export function notifyWindowReady(): void {
  void window.setupWindowReady?.();
}
