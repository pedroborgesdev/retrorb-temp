import { useQueryClient } from '@tanstack/react-query';
import {
  AlertCircle,
  Code2,
  ExternalLink,
  FileUp,
  FolderOpen,
  FolderSync,
  Info,
	KeyRound,
  Layers3,
  LoaderCircle,
  Trash2,
} from 'lucide-react';
import { useRef, useState, type ChangeEvent, type CSSProperties, type DragEvent } from 'react';
import { Link } from 'react-router-dom';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import { desktopApi } from '../api/desktop';
import { providersApi } from '../api/providers';
import { PageBackdrop } from '../components/PageBackdrop';
import { PageHeading } from '../components/PageHeading';
import { SourceMark } from '../components/SourceMark';
import { EmptyState, LoadingState, button, input, primaryButton } from '../components/ui';
import { PROVIDERS_QUERY_KEY, useProviders } from '../hooks/useProviders';
import { useCatalogT } from '../i18n/catalog';
import { useLibrary } from '../store/useLibrary';
import type { ProvidersResponse } from '../types/contracts';

const YAML_ACCEPT = '.yaml,.yml,text/yaml,application/x-yaml';

function isSupportedYamlFilename(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return lower.endsWith('.yaml') || lower.endsWith('.yml');
}

export function SourcesPage() {
  const t = useCatalogT();
  const queryClient = useQueryClient();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const { providers, importDir, sourceFiles, isDiscovered, isLoading, isError, error } = useProviders();
  const preferences = useLibrary((s) => s.preferences);
  const setPreferences = useLibrary((s) => s.setPreferences);
  const reconcileProviders = useLibrary((s) => s.reconcileProviders);
  const setNotice = useLibrary((s) => s.setNotice);
  const sourceErrors = useLibrary((s) => s.sourceErrors);

  const [dragActive, setDragActive] = useState(false);
  const [busyAction, setBusyAction] = useState<'import' | 'reload' | string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [showManual, setShowManual] = useState(false);
  const [manualFilename, setManualFilename] = useState('provider.yaml');
  const [manualYaml, setManualYaml] = useState('');
  const [confirmRemoveId, setConfirmRemoveId] = useState<string | null>(null);

  async function applyRuntimeUpdate(
    payload: ProvidersResponse,
    opts?: { autoEnableId?: string; deletedId?: string },
  ) {
    queryClient.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: payload.providers,
      import_dir: payload.import_dir,
      source_files: payload.source_files,
    });

    if (opts?.deletedId) {
      const current = useLibrary.getState().preferences;
      setPreferences({
        enabledSources: current.enabledSources.filter((id) => id !== opts.deletedId),
        knownSources: (current.knownSources ?? []).filter((id) => id !== opts.deletedId),
      });
    }

    reconcileProviders(payload.providers);

    if (opts?.autoEnableId) {
      const currentEnabled = useLibrary.getState().preferences.enabledSources;
      if (!currentEnabled.includes(opts.autoEnableId)) {
        setPreferences({ enabledSources: [...currentEnabled, opts.autoEnableId] });
      }
    }

    await Promise.all([
      queryClient.invalidateQueries({ queryKey: PROVIDERS_QUERY_KEY }),
      queryClient.invalidateQueries({ queryKey: ['consoles'] }),
      queryClient.invalidateQueries({ queryKey: ['search'] }),
    ]);
  }

  async function handleFileUpload(file: File) {
    if (!isSupportedYamlFilename(file.name)) {
      setActionError(t('sources.errorInvalidExtension'));
      return;
    }
    setActionError(null);
    setBusyAction('import');
    try {
      const resp = await providersApi.importFile(file);
      await applyRuntimeUpdate(resp, { autoEnableId: resp.imported.id });
      setNotice(t('sources.noticeImported', { label: resp.imported.label, file: resp.source_file }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('sources.errorImportFile'));
    } finally {
      setBusyAction(null);
      if (fileInputRef.current) {
        fileInputRef.current.value = '';
      }
    }
  }

  function onFileInputChange(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    if (file) {
      void handleFileUpload(file);
    }
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    event.stopPropagation();
    setDragActive(false);
    const file = event.dataTransfer.files?.[0];
    if (file) {
      void handleFileUpload(file);
    }
  }

  async function handleManualImport() {
    if (!manualYaml.trim()) {
      setActionError(t('sources.errorEmptyYaml'));
      return;
    }
    setActionError(null);
    setBusyAction('import');
    try {
      const resp = await providersApi.importYaml(manualYaml, manualFilename.trim() || 'provider.yaml');
      await applyRuntimeUpdate(resp, { autoEnableId: resp.imported.id });
      setManualYaml('');
      setShowManual(false);
      setNotice(t('sources.noticeImported', { label: resp.imported.label, file: resp.source_file }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('sources.errorValidateYaml'));
    } finally {
      setBusyAction(null);
    }
  }

  async function handleReload() {
    setActionError(null);
    setBusyAction('reload');
    try {
      const resp = await providersApi.reload();
      await applyRuntimeUpdate(resp);
      setNotice(
        resp.providers.length === 1
          ? t('sources.noticeReloadedOne', { count: resp.providers.length })
          : t('sources.noticeReloadedMany', { count: resp.providers.length }),
      );
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('sources.errorReload'));
    } finally {
      setBusyAction(null);
    }
  }

  async function handleDelete(id: string, label: string) {
    setActionError(null);
    setBusyAction(id);
    try {
      const resp = await providersApi.remove(id);
      setConfirmRemoveId(null);
      await applyRuntimeUpdate(resp, { deletedId: id });
      setNotice(t('sources.noticeRemoved', { label }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('sources.errorRemove'));
    } finally {
      setBusyAction(null);
    }
  }

  const isBusy = busyAction !== null;
  const enabledInSearchCount = preferences.enabledSources.filter((source) =>
    providers.some(
      (provider) => provider.id === source && (provider.captcha?.required !== true || provider.captcha.solver === 'flaresolverr' || Boolean(preferences.captchaApiKey.trim())),
    ),
  ).length;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageBackdrop src={definitiveWallpaperUrl} />
      <PageHeading
        eyebrow={t('sources.eyebrow')}
        title={t('sources.title')}
        description={t('sources.description')}
        icon={Layers3}
        palette="orange"
        translucent
      >
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={isBusy}
            onClick={() => void handleReload()}
            className={button}
          >
            {busyAction === 'reload' ? (
              <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
            ) : (
              <FolderSync size={14} aria-hidden="true" />
            )}
            <span>{t('sources.reloadFolder')}</span>
          </button>
          <button
            type="button"
            disabled={isBusy}
            onClick={() => fileInputRef.current?.click()}
            className={primaryButton}
          >
            {busyAction === 'import' ? (
              <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
            ) : (
              <FileUp size={14} aria-hidden="true" />
            )}
            <span>{t('sources.importYamlButton')}</span>
          </button>
        </div>
      </PageHeading>

      <section className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-ink/80">
            <span>{t('sources.importDirLabel')}</span>
            <code className="retro-glass-subtle rounded-md border px-2 py-0.5 font-mono text-[11px] text-ink">
              {importDir || 'plugins/'}
            </code>
            {desktopApi.canOpenLocalPath && importDir && (
              <button
                type="button"
                onClick={() => void desktopApi.openLocalPath(importDir).catch((err) => setNotice(err instanceof Error ? err.message : t('sources.errorReload')))}
                className="retro-glass-interactive inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium text-ink transition-colors hover:border-accent/40 hover:text-accent"
              >
                <FolderOpen size={12} aria-hidden="true" />
                <span>{t('sources.openFolder')}</span>
              </button>
            )}
          </div>
          <button
            type="button"
            aria-expanded={showManual}
            onClick={() => setShowManual((v) => !v)}
            className="retro-glass-interactive inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium text-accent transition-colors"
          >
            <Code2 size={13} aria-hidden="true" />
            <span>{showManual ? t('sources.hideEditor') : t('sources.pasteManually')}</span>
          </button>
        </div>

        <input
          ref={fileInputRef}
          type="file"
          accept={YAML_ACCEPT}
          aria-label={t('sources.fileInputAria')}
          className="hidden"
          onChange={onFileInputChange}
        />

        <div
          style={{ '--stagger': 1 } as CSSProperties}
          onDragOver={(e) => {
            e.preventDefault();
            e.stopPropagation();
            if (!dragActive) setDragActive(true);
          }}
          onDragLeave={(e) => {
            e.preventDefault();
            e.stopPropagation();
            setDragActive(false);
          }}
          onDrop={onDrop}
          className={`retro-rise retro-glass flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed px-4 py-6 text-center shadow-lg transition-colors sm:rounded-[20px] sm:py-7 ${
            dragActive ? 'border-accent bg-accent/10' : 'hover:border-accent/50'
          }`}
        >
          <div className="retro-glass-subtle flex size-10 items-center justify-center rounded-xl border text-accent shadow-xs">
            <FileUp size={18} aria-hidden="true" />
          </div>
          <p className="text-xs font-medium text-ink sm:text-sm">
            {t('sources.dropzonePrefix')}<code className="font-mono text-accent">.yaml</code>{t('sources.dropzoneSuffix')}
          </p>
          <p className="max-w-md text-[11px] text-muted">
            {t('sources.dropzoneDescription')}
          </p>
          <button
            type="button"
            disabled={isBusy}
            onClick={() => fileInputRef.current?.click()}
            className={`${button} mt-1`}
          >
            {t('sources.selectYamlFile')}
          </button>
        </div>

        {showManual && (
          <div className="retro-glass space-y-3 rounded-2xl border p-3.5 shadow-lg sm:p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label htmlFor="manual-yaml-filename" className="text-xs font-medium text-ink">
                {t('sources.manualLabel')}
              </label>
              <input
                id="manual-yaml-filename"
                type="text"
                value={manualFilename}
                onChange={(e) => setManualFilename(e.target.value)}
                placeholder={t('sources.manualFilenamePlaceholder')}
                aria-label={t('sources.manualFilenameAria')}
                className={`${input} w-full font-mono text-xs sm:w-56`}
              />
            </div>
            <textarea
              value={manualYaml}
              onChange={(e) => setManualYaml(e.target.value)}
              rows={10}
              spellCheck={false}
              aria-label={t('sources.manualContentAria')}
              placeholder={t('sources.manualContentPlaceholder')}
              className={`${input} min-h-[180px] font-mono text-xs leading-5`}
            />
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={isBusy}
                onClick={() => {
                  setShowManual(false);
                  setActionError(null);
                }}
                className={button}
              >
                {t('sources.cancel')}
              </button>
              <button
                type="button"
                disabled={isBusy}
                onClick={() => void handleManualImport()}
                className={primaryButton}
              >
                {busyAction === 'import' && <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />}
                <span>{t('sources.importYamlSubmit')}</span>
              </button>
            </div>
          </div>
        )}

        {(actionError || (isError && error)) && (
          <div
            role="alert"
            className="retro-glass flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 p-3 text-xs text-danger"
          >
            <AlertCircle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
            <p className="min-w-0 flex-1 break-words">
              {actionError || (error instanceof Error ? error.message : t('sources.errorFetchApi'))}
            </p>
          </div>
        )}
      </section>

      {isLoading && !isDiscovered ? (
        <LoadingState label={t('sources.loading')} />
      ) : providers.length === 0 ? (
        <EmptyState
          icon={Layers3}
          title={t('sources.emptyTitle')}
          description={t('sources.emptyDescription')}
        />
      ) : (
        <section
          aria-label={t('sources.importedSectionAria')}
          className="space-y-3"
        >
          <div className="retro-glass-strong flex items-center justify-between gap-2 rounded-xl border px-3 py-2">
            <h2 className="text-xs font-semibold uppercase tracking-wider text-ink/85">
              {t('sources.activeCount', { count: providers.length })}
            </h2>
            <span className="retro-glass-subtle rounded-full border px-2.5 py-0.5 text-[11px] text-muted">
              {enabledInSearchCount === 1
                ? t('sources.enabledInSearchOne', { count: enabledInSearchCount })
                : t('sources.enabledInSearchMany', { count: enabledInSearchCount })}
            </span>
          </div>
          <div className="space-y-2.5">
            {providers.map((provider, index) => {
              const source = provider.id;
              const enabled = preferences.enabledSources.includes(source);
              const file = sourceFiles[source];
              const isConfirming = confirmRemoveId === source;
              const isDeletingThis = busyAction === source;
              const runtimeError = sourceErrors[source];
              const missingCaptchaKey = provider.captcha?.required === true && provider.captcha.solver !== 'flaresolverr' && !preferences.captchaApiKey.trim();
              const enabledInSearch = enabled && !missingCaptchaKey;

              return (
                <div key={source} style={{ '--stagger': index + 2 } as CSSProperties} className="retro-rise retro-glass rounded-2xl border px-4 py-3.5 shadow-md sm:px-5 sm:py-4">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex min-w-0 flex-1 items-center gap-3">
                      <SourceMark source={source} />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="truncate text-sm font-medium text-ink">{provider.label}</h3>
                          <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 font-mono text-[10px] text-muted">
                            {source}
                          </span>
                          {file && (
                            <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 font-mono text-[10px] text-accent">
                              {file}
                            </span>
                          )}
                        </div>
                        <p className="mt-0.5 truncate text-[11px] text-muted">
                          {provider.domain} · {missingCaptchaKey ? t('sources.status.missingCaptcha') : enabled ? t('sources.status.enabled') : t('sources.status.disabled')}
                        </p>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-3">
                      <button
                        type="button"
                        role="switch"
                        aria-checked={enabledInSearch}
                        aria-label={t('sources.enableAria', { label: provider.label })}
                        disabled={isBusy || missingCaptchaKey}
                        onClick={() =>
                          setPreferences({
                            enabledSources: enabled
                              ? preferences.enabledSources.filter((s) => s !== source)
                              : [...preferences.enabledSources, source],
                          })
                        }
                        className={`flex h-5 w-9 items-center rounded-full p-0.5 transition-colors focus-visible:outline-2 focus-visible:outline-accent ${
                          enabledInSearch ? 'bg-accent' : 'bg-line'
                        } disabled:cursor-not-allowed disabled:opacity-40`}
                      >
                        <span
                          className={`size-4 rounded-full bg-white transition-transform ${
                            enabledInSearch ? 'translate-x-4' : ''
                          }`}
                        />
                      </button>

                      {missingCaptchaKey ? (
                        <Link to="/settings?tab=captchas" className="inline-flex items-center gap-1.5 rounded-lg border border-danger/35 bg-danger/10 px-2.5 py-1.5 text-[11px] font-medium text-danger hover:bg-danger/15">
                          <KeyRound size={12} aria-hidden="true" />
                          <span>{t('sources.configureCaptcha')}</span>
                        </Link>
                      ) : (
                        <Link
                          aria-label={t('sources.exploreSourceAria', { label: provider.label })}
                          to={`/explore?source=${encodeURIComponent(source)}`}
                          className="retro-glass-interactive inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/40 hover:text-accent"
                        >
                          <ExternalLink size={12} aria-hidden="true" />
                          <span>{t('sources.exploreAction')}</span>
                        </Link>
                      )}

                      {isConfirming ? (
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => void handleDelete(source, provider.label)}
                            className="inline-flex min-h-8 items-center gap-1 rounded-lg border border-danger/40 bg-danger/15 px-2.5 py-1 text-[11px] font-semibold text-danger transition-colors hover:bg-danger/25 disabled:opacity-40"
                          >
                            {isDeletingThis && <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />}
                            <span>{t('sources.confirm')}</span>
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => setConfirmRemoveId(null)}
                            className="retro-glass-interactive inline-flex min-h-8 items-center rounded-lg border px-2.5 py-1 text-[11px] text-muted hover:text-ink"
                          >
                            {t('sources.cancel')}
                          </button>
                        </div>
                      ) : (
                        <button
                          type="button"
                          disabled={isBusy}
                          aria-label={t('sources.removeAria', { label: provider.label })}
                          onClick={() => setConfirmRemoveId(source)}
                          className="retro-glass-interactive inline-flex min-h-8 items-center gap-1 rounded-lg border px-2.5 py-1 text-[11px] text-muted transition-colors hover:border-danger/40 hover:bg-danger/10 hover:text-danger disabled:opacity-40"
                        >
                          <Trash2 size={12} aria-hidden="true" />
                          <span>{t('sources.remove')}</span>
                        </button>
                      )}
                    </div>
                  </div>
                  {runtimeError && (
                    <p className="mt-2.5 flex items-start gap-2 text-[11px] leading-5 text-danger">
                      <Info size={13} className="mt-0.5 shrink-0" aria-hidden="true" />
                      <span>{runtimeError.message}</span>
                    </p>
                  )}
                </div>
              );
            })}
          </div>
        </section>
      )}
    </div>
  );
}
