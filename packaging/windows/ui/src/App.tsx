import { useCallback, useEffect, useRef, useState, type CSSProperties, type MouseEvent } from 'react';
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  Check,
  ChevronDown,
  Download,
  FolderOpen,
  Globe,
  LoaderCircle,
  Minus,
  PackageCheck,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react';
import retrorbLogoUrl from '../../../../public/icons/retrorb-64.png';
import retrorbHeroLogoUrl from '../../../../public/icons/retrorb-128.png';
import backdropUrl from './assets/backdrop.jpg';
import {
  beginWindowDrag,
  closeSetupWindow,
  finishSetup,
  getSetupContext,
  minimizeSetupWindow,
  notifyWindowReady,
  pickInstallFolder,
  startInstall,
  startUninstall,
  startUpdate,
  subscribeSetupEvents,
  type SetupContext,
  type SetupEventPayload,
} from './bridge';
import { formatBytes, LANGUAGE_OPTIONS, translate, type MessageKey, type SetupLang } from './i18n';

type InstallStep = 'welcome' | 'options' | 'installing' | 'done';
type UninstallStep = 'confirm' | 'removing' | 'done';

const buttonBase =
  'inline-flex min-h-10 items-center justify-center gap-2 rounded-[10px] border px-4 py-2 text-[13px] font-medium whitespace-nowrap transition-all duration-150 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40';
const button = `${buttonBase} retro-glass-interactive text-ink`;
const primaryButton = `${buttonBase} border-transparent bg-accent font-semibold text-on-accent hover:bg-accent/85 shadow-md`;
const dangerButton = `${buttonBase} border-danger/40 bg-danger/15 font-semibold text-danger hover:bg-danger/25`;
const inputClass =
  'retro-glass-subtle min-h-10 w-full rounded-[10px] border px-3 py-2 font-mono text-xs text-ink transition-colors duration-150 placeholder:text-muted hover:border-muted/60 focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent';

const BACKDROP_MASK =
  'linear-gradient(to bottom, black 0%, rgba(0, 0, 0, 0.78) 25%, rgba(0, 0, 0, 0.35) 100%, transparent 100%)';

function WallpaperBackdrop() {
  return (
    <div aria-hidden="true" className="pointer-events-none fixed inset-x-0 top-9 bottom-0 z-0 overflow-hidden bg-canvas">
      <div
        className="relative size-full"
        style={{ maskImage: BACKDROP_MASK, WebkitMaskImage: BACKDROP_MASK }}
      >
        <img
          src={backdropUrl}
          alt=""
          className="size-full object-cover object-center"
          style={{ opacity: 0.85 }}
        />
        <div className="pointer-events-none absolute inset-0 bg-gradient-to-b from-transparent via-canvas/35 to-canvas" />
      </div>
    </div>
  );
}

function LanguageMenu({
  lang,
  onSelect,
}: {
  lang: SetupLang;
  onSelect: (next: SetupLang) => void;
}) {
  const [open, setOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);
  const current = LANGUAGE_OPTIONS.find((item) => item.value === lang) ?? LANGUAGE_OPTIONS[0];

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false);
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  return (
    <div ref={menuRef} data-no-drag className="relative mr-2">
      <button
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={translate(lang, 'languageAria')}
        onClick={() => setOpen((prev) => !prev)}
        className="inline-flex h-6 items-center gap-1.5 rounded-md border border-line/80 bg-[#222428] px-2 font-mono text-[10px] font-semibold uppercase text-muted transition-colors hover:border-accent/60 hover:text-ink"
      >
        <Globe size={11} className="text-accent" />
        <span>{current.code}</span>
        <ChevronDown size={11} className={`transition-transform duration-150 ${open ? 'rotate-180' : ''}`} />
      </button>

      {open && (
        <div
          role="listbox"
          aria-label={translate(lang, 'languageAria')}
          className="absolute right-0 top-8 z-50 w-44 rounded-xl border border-line bg-[#1D1F23] p-1 shadow-2xl"
        >
          {LANGUAGE_OPTIONS.map((option) => {
            const active = option.value === lang;
            return (
              <button
                key={option.value}
                type="button"
                role="option"
                aria-selected={active}
                onClick={() => {
                  onSelect(option.value);
                  setOpen(false);
                }}
                className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors ${
                  active ? 'bg-accent/15 font-semibold text-accent' : 'text-ink hover:bg-hover'
                }`}
              >
                <span className="truncate">{option.label}</span>
                {active && <Check size={12} className="shrink-0 text-accent" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

function TitleBar({
  subtitle,
  lang,
  onSelectLang,
  showLangToggle,
  disableClose,
}: {
  subtitle?: string;
  lang: SetupLang;
  onSelectLang: (next: SetupLang) => void;
  showLangToggle: boolean;
  disableClose: boolean;
}) {
  const t = (key: MessageKey) => translate(lang, key);
  const handleMouseDown = (event: MouseEvent<HTMLElement>) => {
    if (event.button !== 0) return;
    if ((event.target as HTMLElement).closest('button, [data-no-drag]')) return;
    beginWindowDrag();
  };

  return (
    <header
      onMouseDown={handleMouseDown}
      className="relative z-30 flex h-9 shrink-0 select-none items-center justify-between border-b border-line/80 bg-[#16171A] text-muted"
    >
      <div className="flex h-full items-center px-4">
        <img src={retrorbLogoUrl} alt="" className="size-5" />
      </div>
      <div className="pointer-events-none absolute inset-0 flex items-center justify-center gap-1.5">
        <span className="font-display text-[11px] font-semibold tracking-wide text-muted/90">Retrorb</span>
        {subtitle ? <span className="font-mono text-[10px] text-muted/60">{subtitle}</span> : null}
      </div>
      <div className="flex h-full items-center">
        {showLangToggle && <LanguageMenu lang={lang} onSelect={onSelectLang} />}
        <button
          type="button"
          aria-label={t('minimizeAria')}
          onClick={minimizeSetupWindow}
          className="flex h-full items-center px-3.5 transition-colors hover:bg-hover hover:text-ink"
        >
          <Minus size={13} />
        </button>
        <button
          type="button"
          aria-label={t('closeAria')}
          disabled={disableClose}
          onClick={closeSetupWindow}
          className="flex h-full items-center px-3.5 transition-colors hover:bg-brand-coral hover:text-brand-ink disabled:pointer-events-none disabled:opacity-35"
        >
          <X size={14} />
        </button>
      </div>
    </header>
  );
}

function BrandPill({ label }: { label: string }) {
  return (
    <div className="inline-flex items-center gap-2 rounded-full border border-white/10 bg-white/5 px-3 py-1 font-mono text-[10px] font-semibold uppercase tracking-[0.14em] text-paper/85">
      <span aria-hidden="true" className="flex items-center gap-1">
        <span className="size-1.5 rounded-full bg-brand-orange" />
        <span className="size-1.5 rounded-full bg-brand-coral" />
        <span className="size-1.5 rounded-full bg-brand-gold" />
      </span>
      <span>{label}</span>
    </div>
  );
}

function ThemeCheckbox({
  checked,
  onChange,
  className = '',
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  className?: string;
}) {
  return (
    <span className={`relative inline-flex size-4 shrink-0 items-center justify-center ${className}`}>
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.currentTarget.checked)}
        className="peer sr-only"
      />
      <span
        aria-hidden="true"
        className={`flex size-4 items-center justify-center rounded-[5px] border transition-colors peer-focus-visible:ring-2 peer-focus-visible:ring-accent/55 ${
          checked
            ? 'border-accent bg-accent text-on-accent shadow-[0_0_0_1px_rgba(255,139,62,0.25)]'
            : 'border-line bg-inset text-transparent hover:border-accent/60'
        }`}
      >
        <Check size={12} strokeWidth={3} />
      </span>
    </span>
  );
}

function ColorPanelShell({ children, className = '' }: { children: React.ReactNode; className?: string }) {
  return (
    <section
      style={{ '--lume-color': 'var(--retro-accent)' } as CSSProperties}
      className={`retro-glass-strong retro-lume-rim relative isolate flex min-h-0 flex-1 flex-col overflow-hidden rounded-[22px] border p-6 text-ink shadow-2xl ${className}`}
    >
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange" />
      <div
        aria-hidden="true"
        className="retro-lume-wash pointer-events-none absolute inset-0 -z-10"
        style={{ '--lume-color': 'var(--retro-accent)' } as CSSProperties}
      />
      <div aria-hidden="true" className="retro-grain pointer-events-none absolute inset-0 -z-10" />
      {children}
    </section>
  );
}

function resolveInitialLang(rawLocale: string | undefined): SetupLang {
  const matched = LANGUAGE_OPTIONS.find((item) => item.value === rawLocale);
  return matched ? matched.value : 'en';
}

export function App() {
  const [ctx, setCtx] = useState<SetupContext | null>(null);
  const [lang, setLang] = useState<SetupLang>('pt-BR');

  const [installStep, setInstallStep] = useState<InstallStep>('welcome');
  const [installDir, setInstallDir] = useState('');
  const [desktopShortcut, setDesktopShortcut] = useState(true);
  const [startMenuShortcut, setStartMenuShortcut] = useState(true);
  const [launchApp, setLaunchApp] = useState(true);

  const [uninstallStep, setUninstallStep] = useState<UninstallStep>('confirm');
  const [removeUserData, setRemoveUserData] = useState(false);

  const [progress, setProgress] = useState<SetupEventPayload>({ type: 'progress', stage: 'starting', percent: 0 });
  const [opError, setOpError] = useState<string | null>(null);

  const t = useCallback(
    (key: MessageKey, params?: Record<string, string | number>) => translate(lang, key, params),
    [lang],
  );

  useEffect(() => {
    let active = true;
    void getSetupContext().then((loaded) => {
      if (!active) return;
      setCtx(loaded);
      setLang(resolveInitialLang(loaded.locale));
      setInstallDir(loaded.existingInstallDir || loaded.defaultInstallDir);

      if (loaded.mode === 'update') {
        setProgress({ type: 'progress', stage: 'waiting_app', percent: 5 });
        void startUpdate().catch((err) => {
          setOpError(err instanceof Error ? err.message : String(err));
        });
      }
    });

    const unsub = subscribeSetupEvents((payload) => {
      if (payload.type === 'progress') {
        setProgress(payload);
      } else if (payload.type === 'done') {
        setProgress({ ...payload, percent: 100 });
        setInstallStep((prev) => (prev === 'installing' ? 'done' : prev));
        setUninstallStep((prev) => (prev === 'removing' ? 'done' : prev));
      } else if (payload.type === 'error') {
        setOpError(payload.message || 'Unexpected error.');
      }
    });

    return () => {
      active = false;
      unsub();
    };
  }, []);

  useEffect(() => {
    if (!ctx) return;
    let raf2 = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        notifyWindowReady();
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      if (raf2) window.cancelAnimationFrame(raf2);
    };
  }, [ctx]);

  const handleBrowse = async () => {
    const chosen = await pickInstallFolder(installDir);
    if (chosen) setInstallDir(chosen);
  };

  const handleStartInstall = async () => {
    setOpError(null);
    setProgress({ type: 'progress', stage: 'starting', percent: 4 });
    setInstallStep('installing');
    try {
      await startInstall({ installDir, desktopShortcut, startMenuShortcut });
    } catch (err) {
      setOpError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleStartUninstall = async () => {
    setOpError(null);
    setProgress({ type: 'progress', stage: 'closing', percent: 10 });
    setUninstallStep('removing');
    try {
      await startUninstall({ removeUserData });
    } catch (err) {
      setOpError(err instanceof Error ? err.message : String(err));
    }
  };

  if (!ctx) {
    return (
      <div className="relative flex h-full flex-col overflow-hidden bg-canvas">
        <WallpaperBackdrop />
        <TitleBar
          subtitle="Setup"
          lang={lang}
          onSelectLang={setLang}
          showLangToggle={false}
          disableClose={false}
        />
        <div className="relative z-10 flex flex-1 items-center justify-center">
          <LoaderCircle size={24} className="animate-spin text-accent" />
        </div>
      </div>
    );
  }

  const stageStatusText = (() => {
    if (ctx.mode === 'update') {
      switch (progress.stage) {
        case 'waiting_app':
          return t('updateStagePrep');
        case 'extracting':
          return t('updateStageExtract', { done: progress.filesDone ?? 0, total: progress.filesTotal ?? 0 });
        case 'launching':
          return t('updateStageLaunch');
        default:
          return t('updateStageFinalizing');
      }
    }
    switch (progress.stage) {
      case 'closing':
        return t('stageClosing');
      case 'extracting':
        return t('stageExtracting', { done: progress.filesDone ?? 0, total: progress.filesTotal ?? 0 });
      case 'finalizing':
        return t('stageFinalizing');
      default:
        return t('stageStarting');
    }
  })();

  if (ctx.mode === 'update') {
    const version = progress.version || ctx.version || 'latest';
    return (
      <div className="relative flex h-full flex-col overflow-hidden border border-line/70 bg-canvas">
        <WallpaperBackdrop />
        <TitleBar
          subtitle={`v${version.replace(/^v/i, '')}`}
          lang={lang}
          onSelectLang={setLang}
          showLangToggle={false}
          disableClose={!opError}
        />
        <main className="relative z-10 flex min-h-0 flex-1 p-4">
          <ColorPanelShell className="items-center justify-center p-5 text-center">
            <img
              src={retrorbHeroLogoUrl}
              alt="Retrorb"
              className="mb-2.5 size-14 drop-shadow-[0_8px_20px_rgba(0,0,0,0.45)]"
            />
            <h1 className="font-display text-lg font-semibold tracking-tight text-ink">{t('updateTitle')}</h1>
            <p className="mt-0.5 font-mono text-[11px] font-medium text-accent">{t('updateSubtitle', { version })}</p>

            {opError ? (
              <div className="mt-4 w-full space-y-3">
                <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 p-3 text-left text-xs text-danger">
                  <AlertCircle size={15} className="mt-0.5 shrink-0" />
                  <span className="break-words">{opError}</span>
                </div>
                <button type="button" className={button} onClick={closeSetupWindow}>
                  {t('closeBtn')}
                </button>
              </div>
            ) : (
              <div className="mt-4 w-full space-y-2">
                <div className="h-2 w-full overflow-hidden rounded-full bg-inset">
                  <div
                    className="h-full rounded-full bg-accent transition-[width] duration-150"
                    style={{ width: `${Math.max(6, Math.min(100, progress.percent ?? 8))}%` }}
                  />
                </div>
                <div className="flex items-center justify-between text-[11px] text-muted">
                  <span className="truncate pr-2">{stageStatusText}</span>
                  <span className="font-mono tabular-nums">{Math.round(progress.percent ?? 0)}%</span>
                </div>
              </div>
            )}
          </ColorPanelShell>
        </main>
      </div>
    );
  }

  if (ctx.mode === 'uninstall') {
    const targetPath = ctx.targetDir || ctx.existingInstallDir || ctx.defaultInstallDir;
    return (
      <div className="relative flex h-full flex-col overflow-hidden border border-line/70 bg-canvas">
        <WallpaperBackdrop />
        <TitleBar
          subtitle="Setup"
          lang={lang}
          onSelectLang={setLang}
          showLangToggle={uninstallStep === 'confirm'}
          disableClose={uninstallStep === 'removing' && !opError}
        />
        <main className="relative z-10 flex min-h-0 flex-1 p-5">
          <ColorPanelShell className="justify-between">
            <div className="retro-rise min-h-0 flex-1 space-y-3 overflow-y-auto pr-1">
              <BrandPill label={t('badgeUninstall')} />
              <div>
                <h1 className="font-display text-2xl font-semibold tracking-tight text-ink">
                  {uninstallStep === 'done'
                    ? t('uninstallDoneTitle')
                    : uninstallStep === 'removing'
                      ? t('uninstallingTitle')
                      : t('uninstallTitle')}
                </h1>
                <p className="mt-1 text-xs leading-5 text-muted">
                  {uninstallStep === 'done'
                    ? t('uninstallDoneDesc')
                    : uninstallStep === 'removing'
                      ? t('uninstallingDesc')
                      : t('uninstallDesc')}
                </p>
              </div>

              {uninstallStep === 'confirm' && (
                <>
                  <div className="retro-glass-subtle rounded-xl border px-3.5 py-2.5 font-mono text-[11px] text-ink break-all">
                    {targetPath}
                  </div>
                  <div className="retro-glass-subtle rounded-xl border p-3 text-xs leading-5 text-muted">
                    {t('uninstallWarning')}
                  </div>
                  <label className="retro-glass-interactive flex cursor-pointer items-start gap-2.5 rounded-xl border p-3 text-xs leading-5 text-ink">
                    <ThemeCheckbox checked={removeUserData} onChange={setRemoveUserData} className="mt-0.5" />
                    <span>{t('removeUserData')}</span>
                  </label>
                </>
              )}

              {uninstallStep === 'removing' && (
                <div className="space-y-3 pt-2">
                  {opError ? (
                    <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 p-3.5 text-xs text-danger">
                      <AlertCircle size={16} className="mt-0.5 shrink-0" />
                      <span className="break-words">{opError}</span>
                    </div>
                  ) : (
                    <div className="retro-glass-subtle space-y-2.5 rounded-xl border p-4">
                      <div className="h-2.5 w-full overflow-hidden rounded-full bg-inset">
                        <div
                          className="h-full rounded-full bg-accent transition-[width] duration-150"
                          style={{ width: `${Math.max(8, progress.percent ?? 20)}%` }}
                        />
                      </div>
                      <p className="text-right font-mono text-[11px] text-muted">{Math.round(progress.percent ?? 0)}%</p>
                    </div>
                  )}
                </div>
              )}

              {uninstallStep === 'done' && (
                <div className="flex size-12 items-center justify-center rounded-2xl border border-success/35 bg-success/15 text-success">
                  <Check size={24} />
                </div>
              )}
            </div>

            <footer className="flex shrink-0 items-center justify-end gap-2 pt-3">
              {uninstallStep === 'confirm' && (
                <>
                  <button type="button" className={button} onClick={closeSetupWindow}>
                    {t('cancelBtn')}
                  </button>
                  <button type="button" className={dangerButton} onClick={handleStartUninstall}>
                    <Trash2 size={14} />
                    <span>{t('uninstallBtn')}</span>
                  </button>
                </>
              )}
              {uninstallStep === 'removing' && opError && (
                <button type="button" className={button} onClick={closeSetupWindow}>
                  {t('closeBtn')}
                </button>
              )}
              {uninstallStep === 'done' && (
                <button type="button" className={primaryButton} onClick={closeSetupWindow}>
                  {t('finishBtn')}
                </button>
              )}
            </footer>
          </ColorPanelShell>
        </main>
      </div>
    );
  }

  const installSteps: InstallStep[] = ['welcome', 'options', 'installing', 'done'];
  const currentIdx = installSteps.indexOf(installStep);
  const resolvedVersion = progress.version || ctx.version || ctx.existingVersion || '0.1.3';

  return (
    <div className="relative flex h-full flex-col overflow-hidden border border-line/70 bg-canvas">
      <WallpaperBackdrop />
      <TitleBar
        subtitle={ctx.version ? `v${ctx.version}` : 'Setup'}
        lang={lang}
        onSelectLang={setLang}
        showLangToggle={installStep === 'welcome' || installStep === 'options'}
        disableClose={installStep === 'installing' && !opError}
      />

      <main className="relative z-10 flex min-h-0 flex-1 p-5">
        <ColorPanelShell className="justify-between">
          <div className="shrink-0 space-y-3.5">
            <div className="flex items-center justify-between gap-3">
              <BrandPill label={t('badgeInstall')} />
              <span className="font-mono text-[10px] text-muted">{t('stepLabel', { current: currentIdx + 1 })}</span>
            </div>

            <div className="flex gap-1.5" aria-hidden="true">
              {installSteps.map((step, index) => (
                <div
                  key={step}
                  className={`h-1 flex-1 rounded-full transition-colors ${index <= currentIdx ? 'bg-accent' : 'bg-inset'}`}
                />
              ))}
            </div>
          </div>

          <div className="flex min-h-0 flex-1 flex-col overflow-y-auto pr-1">
            <div key={installStep} className="retro-rise my-auto py-3">
            {installStep === 'welcome' && (
              <div className="space-y-4">
                <div className="flex items-center gap-5">
                  <img
                    src={retrorbHeroLogoUrl}
                    alt="Retrorb"
                    className="size-20 shrink-0 drop-shadow-[0_10px_24px_rgba(0,0,0,0.45)]"
                  />
                  <div className="min-w-0">
                    <h1 className="font-display text-2xl font-semibold tracking-tight text-ink sm:text-[26px]">
                      {t('welcomeTitle')}
                    </h1>
                    <p className="mt-1.5 text-xs leading-5 text-muted sm:text-[13px]">{t('welcomeDesc')}</p>
                  </div>
                </div>

                {ctx.existingInstallDir && (
                  <div className="rounded-xl border border-accent/35 bg-accent/10 px-3.5 py-2.5 text-xs text-ink">
                    {ctx.existingVersion
                      ? t('existingDetected', { version: ctx.existingVersion })
                      : t('existingDetectedUnknown', { dir: ctx.existingInstallDir })}
                  </div>
                )}

                {ctx.hasPayload ? (
                  <div className="retro-glass-subtle flex items-center justify-between gap-3 rounded-xl border px-4 py-3 text-xs">
                    <span className="flex items-center gap-2 font-medium text-ink">
                      <PackageCheck size={15} className="text-accent" />
                      <span>{t('offlinePackageReady', { version: resolvedVersion })}</span>
                    </span>
                    {ctx.payloadSize > 0 && (
                      <span className="font-mono text-[11px] text-muted">~{formatBytes(ctx.payloadSize)}</span>
                    )}
                  </div>
                ) : (
                  <div className="flex items-start gap-2.5 rounded-xl border border-brand-gold/35 bg-brand-gold/10 px-4 py-3 text-xs leading-5 text-brand-gold">
                    <AlertCircle size={15} className="mt-0.5 shrink-0" />
                    <span>{t('offlinePackageMissing')}</span>
                  </div>
                )}
              </div>
            )}

            {installStep === 'options' && (
              <div className="space-y-4">
                <div>
                  <h1 className="font-display text-2xl font-semibold tracking-tight text-ink">{t('optionsTitle')}</h1>
                  <p className="mt-1 text-xs leading-5 text-muted">{t('optionsDesc')}</p>
                </div>

                <div className="space-y-1.5">
                  <label htmlFor="install-dir-input" className="block text-xs font-medium text-ink">
                    {t('installPathLabel')}
                  </label>
                  <div className="flex gap-2">
                    <input
                      id="install-dir-input"
                      type="text"
                      value={installDir}
                      onChange={(event) => setInstallDir(event.currentTarget.value)}
                      className={inputClass}
                    />
                    <button type="button" className={button} onClick={() => void handleBrowse()}>
                      <FolderOpen size={14} />
                      <span>{t('browseBtn')}</span>
                    </button>
                  </div>
                </div>

                <div className="space-y-2">
                  <p className="text-xs font-medium text-ink">{t('shortcutsLabel')}</p>
                  <label className="retro-glass-interactive flex cursor-pointer items-start gap-3 rounded-xl border p-3.5 text-xs">
                    <ThemeCheckbox checked={desktopShortcut} onChange={setDesktopShortcut} className="mt-0.5" />
                    <span>
                      <span className="block font-semibold text-ink">{t('desktopShortcut')}</span>
                      <span className="mt-0.5 block text-[11px] text-muted">{t('desktopShortcutDesc')}</span>
                    </span>
                  </label>
                  <label className="retro-glass-interactive flex cursor-pointer items-start gap-3 rounded-xl border p-3.5 text-xs">
                    <ThemeCheckbox checked={startMenuShortcut} onChange={setStartMenuShortcut} className="mt-0.5" />
                    <span>
                      <span className="block font-semibold text-ink">{t('startMenuShortcut')}</span>
                      <span className="mt-0.5 block text-[11px] text-muted">{t('startMenuShortcutDesc')}</span>
                    </span>
                  </label>
                </div>
              </div>
            )}

            {installStep === 'installing' && (
              <div className="space-y-4">
                <div>
                  <h1 className="font-display text-2xl font-semibold tracking-tight text-ink">
                    {opError ? t('installFailedTitle') : t('installingTitle')}
                  </h1>
                  <p className="mt-1 text-xs leading-5 text-muted">{t('installingDesc')}</p>
                </div>

                {opError ? (
                  <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 p-3.5 text-xs leading-5 text-danger">
                    <AlertCircle size={16} className="mt-0.5 shrink-0" />
                    <span className="break-words">{opError}</span>
                  </div>
                ) : (
                  <div className="retro-glass-subtle space-y-2.5 rounded-xl border p-4">
                    <div className="flex items-center justify-between text-xs">
                      <span className="flex items-center gap-2 text-ink">
                        <LoaderCircle size={14} className="animate-spin text-accent" />
                        <span>{stageStatusText}</span>
                      </span>
                      <span className="font-mono text-[11px] tabular-nums text-accent">
                        {Math.round(progress.percent ?? 0)}%
                      </span>
                    </div>
                    <div className="h-2.5 w-full overflow-hidden rounded-full bg-inset">
                      <div
                        className="h-full rounded-full bg-accent transition-[width] duration-150"
                        style={{ width: `${Math.max(4, Math.min(100, progress.percent ?? 4))}%` }}
                      />
                    </div>
                  </div>
                )}
              </div>
            )}

            {installStep === 'done' && (
              <div className="space-y-4">
                <div className="flex items-center gap-3.5">
                  <div className="flex size-12 shrink-0 items-center justify-center rounded-2xl border border-success/35 bg-success/15 text-success">
                    <Check size={24} />
                  </div>
                  <div>
                    <h1 className="font-display text-2xl font-semibold tracking-tight text-ink">{t('doneTitle')}</h1>
                    <p className="mt-0.5 text-xs text-muted">{t('doneDesc', { version: resolvedVersion })}</p>
                  </div>
                </div>

                <div className="retro-glass-subtle rounded-xl border px-3.5 py-2.5 font-mono text-[11px] text-ink break-all">
                  {progress.installDir || installDir}
                </div>

                <label className="retro-glass-interactive flex cursor-pointer items-center gap-2.5 rounded-xl border px-3.5 py-3 text-xs font-medium text-ink">
                  <ThemeCheckbox checked={launchApp} onChange={setLaunchApp} />
                  <span>{t('launchAfterClose')}</span>
                </label>
              </div>
            )}
            </div>
          </div>

          <footer className="flex shrink-0 items-center justify-between gap-2 pt-2">
            {installStep === 'options' ? (
              <button type="button" className={button} onClick={() => setInstallStep('welcome')}>
                <ArrowLeft size={14} />
                <span>{t('backBtn')}</span>
              </button>
            ) : (
              <span />
            )}

            {installStep === 'welcome' && (
              <button
                type="button"
                className={primaryButton}
                disabled={!ctx.hasPayload}
                onClick={() => setInstallStep('options')}
              >
                <span>{t('continueBtn')}</span>
                <ArrowRight size={14} />
              </button>
            )}

            {installStep === 'options' && (
              <button
                type="button"
                className={primaryButton}
                disabled={!installDir.trim()}
                onClick={() => void handleStartInstall()}
              >
                <Download size={14} />
                <span>{t('installBtn')}</span>
              </button>
            )}

            {installStep === 'installing' && opError && (
              <div className="flex items-center gap-2">
                <button type="button" className={button} onClick={() => setInstallStep('options')}>
                  <ArrowLeft size={14} />
                  <span>{t('backBtn')}</span>
                </button>
                <button type="button" className={primaryButton} onClick={() => void handleStartInstall()}>
                  <RefreshCw size={14} />
                  <span>{t('retryInstallBtn')}</span>
                </button>
              </div>
            )}

            {installStep === 'done' && (
              <button type="button" className={primaryButton} onClick={() => void finishSetup({ launchApp })}>
                <span>{t('finishBtn')}</span>
                <ArrowRight size={14} />
              </button>
            )}
          </footer>
        </ColorPanelShell>
      </main>
    </div>
  );
}
