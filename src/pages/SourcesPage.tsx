import { useQueryClient } from '@tanstack/react-query';
import {
  AlertCircle,
  Code2,
  ExternalLink,
  FileUp,
  FolderSync,
  Info,
	KeyRound,
  Layers3,
  LoaderCircle,
  Trash2,
} from 'lucide-react';
import { useRef, useState, type ChangeEvent, type CSSProperties, type DragEvent } from 'react';
import { Link } from 'react-router-dom';
import { providersApi } from '../api/providers';
import { PageHeading } from '../components/PageHeading';
import { SourceMark } from '../components/SourceMark';
import { EmptyState, LoadingState, button, input, primaryButton } from '../components/ui';
import { PROVIDERS_QUERY_KEY, useProviders } from '../hooks/useProviders';
import { useLibrary } from '../store/useLibrary';
import type { ProvidersResponse } from '../types/contracts';

const YAML_ACCEPT = '.yaml,.yml,text/yaml,application/x-yaml';

function isSupportedYamlFilename(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return lower.endsWith('.yaml') || lower.endsWith('.yml');
}

export function SourcesPage() {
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
      setActionError('Selecione um arquivo com extensão .yaml ou .yml.');
      return;
    }
    setActionError(null);
    setBusyAction('import');
    try {
      const resp = await providersApi.importFile(file);
      await applyRuntimeUpdate(resp, { autoEnableId: resp.imported.id });
      setNotice(`Fonte "${resp.imported.label}" importada (${resp.source_file}).`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível importar o arquivo YAML.');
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
      setActionError('Cole o conteúdo YAML da fonte antes de importar.');
      return;
    }
    setActionError(null);
    setBusyAction('import');
    try {
      const resp = await providersApi.importYaml(manualYaml, manualFilename.trim() || 'provider.yaml');
      await applyRuntimeUpdate(resp, { autoEnableId: resp.imported.id });
      setManualYaml('');
      setShowManual(false);
      setNotice(`Fonte "${resp.imported.label}" importada (${resp.source_file}).`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível validar o conteúdo YAML.');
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
      setNotice(`Pasta de fontes recarregada (${resp.providers.length} ativa${resp.providers.length === 1 ? '' : 's'}).`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível recarregar a pasta de fontes.');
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
      setNotice(`Fonte "${label}" removida.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível remover a fonte.');
    } finally {
      setBusyAction(null);
    }
  }

  const isBusy = busyAction !== null;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeading
        eyebrow="Catálogo YAML"
        title="Fontes"
        description="Gerencie fontes de busca declarativas via arquivos .yaml sem provedores embutidos no servidor."
        icon={Layers3}
        palette="teal"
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
            <span>Recarregar pasta</span>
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
            <span>Importar .yaml</span>
          </button>
        </div>
      </PageHeading>

      <section
        style={{ '--stagger': 1 } as CSSProperties}
        className="retro-rise relative overflow-hidden rounded-2xl border border-line bg-surface p-4 shadow-sm sm:rounded-[20px] sm:p-5"
      >
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2 text-muted">
            <span>Pasta de importação:</span>
            <code className="rounded-md border border-line bg-inset px-2 py-0.5 font-mono text-[11px] text-ink">
              {importDir || 'api/providers'}
            </code>
          </div>
          <button
            type="button"
            aria-expanded={showManual}
            onClick={() => setShowManual((v) => !v)}
            className="inline-flex items-center gap-1.5 text-xs font-medium text-accent transition-colors hover:underline"
          >
            <Code2 size={13} aria-hidden="true" />
            <span>{showManual ? 'Ocultar editor YAML' : 'Colar YAML manualmente'}</span>
          </button>
        </div>

        <input
          ref={fileInputRef}
          type="file"
          accept={YAML_ACCEPT}
          aria-label="Selecionar arquivo YAML de fonte"
          className="hidden"
          onChange={onFileInputChange}
        />

        <div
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
          className={`flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed px-4 py-6 text-center transition-colors ${
            dragActive ? 'border-accent bg-accent/10' : 'border-line bg-inset/50 hover:border-accent/50'
          }`}
        >
          <div className="flex size-10 items-center justify-center rounded-xl border border-line bg-surface text-accent shadow-xs">
            <FileUp size={18} aria-hidden="true" />
          </div>
          <p className="text-xs font-medium text-ink sm:text-sm">
            Arraste um arquivo <code className="font-mono text-accent">.yaml</code> aqui ou escolha do dispositivo
          </p>
          <p className="max-w-md text-[11px] text-muted">
            O manifesto é validado contra o motor genérico, salvo na pasta de importação e ativado imediatamente na busca.
          </p>
          <button
            type="button"
            disabled={isBusy}
            onClick={() => fileInputRef.current?.click()}
            className={`${button} mt-1`}
          >
            Selecionar arquivo .yaml
          </button>
        </div>

        {showManual && (
          <div className="mt-4 space-y-3 rounded-xl border border-line bg-inset/40 p-3.5 sm:p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label htmlFor="manual-yaml-filename" className="text-xs font-medium text-ink">
                Colar manifesto YAML
              </label>
              <input
                id="manual-yaml-filename"
                type="text"
                value={manualFilename}
                onChange={(e) => setManualFilename(e.target.value)}
                placeholder="minha_fonte.yaml"
                aria-label="Nome do arquivo YAML"
                className={`${input} w-full font-mono text-xs sm:w-56`}
              />
            </div>
            <textarea
              value={manualYaml}
              onChange={(e) => setManualYaml(e.target.value)}
              rows={10}
              spellCheck={false}
              aria-label="Conteúdo YAML da fonte"
              placeholder={'schema_version: 1\nprovider:\n  id: minha_fonte\n  label: Minha Fonte\n...'}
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
                Cancelar
              </button>
              <button
                type="button"
                disabled={isBusy}
                onClick={() => void handleManualImport()}
                className={primaryButton}
              >
                {busyAction === 'import' && <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />}
                <span>Importar YAML</span>
              </button>
            </div>
          </div>
        )}

        {(actionError || (isError && error)) && (
          <div
            role="alert"
            className="mt-4 flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 p-3 text-xs text-danger"
          >
            <AlertCircle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
            <p className="min-w-0 flex-1 break-words">
              {actionError || (error instanceof Error ? error.message : 'Erro ao consultar fontes na API.')}
            </p>
          </div>
        )}
      </section>

      {isLoading && !isDiscovered ? (
        <LoadingState label="Carregando fontes importadas…" />
      ) : providers.length === 0 ? (
        <EmptyState
          icon={Layers3}
          title="Nenhuma fonte importada"
          description="Não há provedores embutidos no aplicativo. Importe um arquivo .yaml acima ou adicione arquivos na pasta configurada e clique em Recarregar pasta."
        />
      ) : (
        <section
          aria-label="Fontes importadas"
          style={{ '--stagger': 2 } as CSSProperties}
          className="retro-rise overflow-hidden rounded-2xl border border-line bg-surface shadow-sm sm:rounded-[20px]"
        >
          <div className="flex items-center justify-between border-b border-line px-4 py-3 sm:px-5">
            <h2 className="text-xs font-semibold uppercase tracking-wider text-muted">
              Fontes ativas ({providers.length})
            </h2>
            <span className="text-[11px] text-muted">
              {preferences.enabledSources.filter((source) => providers.some(
                (provider) => provider.id === source && (provider.captcha?.required !== true || Boolean(preferences.captchaApiKey.trim())),
              )).length} habilitadas na busca
            </span>
          </div>
          <div className="divide-y divide-line">
            {providers.map((provider) => {
              const source = provider.id;
              const enabled = preferences.enabledSources.includes(source);
              const file = sourceFiles[source];
              const isConfirming = confirmRemoveId === source;
              const isDeletingThis = busyAction === source;
              const runtimeError = sourceErrors[source];
              const missingCaptchaKey = provider.captcha?.required === true && !preferences.captchaApiKey.trim();
              const enabledInSearch = enabled && !missingCaptchaKey;

              return (
                <div key={source} className="px-4 py-3.5 sm:px-5 sm:py-4">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex min-w-0 flex-1 items-center gap-3">
                      <SourceMark source={source} />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="truncate text-sm font-medium text-ink">{provider.label}</h3>
                          <span className="rounded-md border border-line bg-inset px-1.5 py-0.5 font-mono text-[10px] text-muted">
                            {source}
                          </span>
                          {file && (
                            <span className="rounded-md border border-line bg-inset px-1.5 py-0.5 font-mono text-[10px] text-accent">
                              {file}
                            </span>
                          )}
                        </div>
                        <p className="mt-0.5 truncate text-[11px] text-muted">
                          {provider.domain} · {missingCaptchaKey ? 'Inoperante: configure a chave do resolvedor de CAPTCHA' : enabled ? 'Incluída nas pesquisas e na aba Todas' : 'Desabilitada nas pesquisas'}
                        </p>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-3">
                      <button
                        type="button"
                        role="switch"
                        aria-checked={enabledInSearch}
                        aria-label={`Habilitar ${provider.label}`}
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
                          <span>Configurar CAPTCHA</span>
                        </Link>
                      ) : (
                        <Link
                          aria-label={`Explorar jogos de ${provider.label}`}
                          to={`/explore?source=${encodeURIComponent(source)}`}
                          className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-inset px-2.5 py-1.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/40 hover:text-accent"
                        >
                          <ExternalLink size={12} aria-hidden="true" />
                          <span>Explorar</span>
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
                            <span>Confirmar</span>
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => setConfirmRemoveId(null)}
                            className="inline-flex min-h-8 items-center rounded-lg border border-line bg-surface px-2.5 py-1 text-[11px] text-muted hover:bg-hover hover:text-ink"
                          >
                            Cancelar
                          </button>
                        </div>
                      ) : (
                        <button
                          type="button"
                          disabled={isBusy}
                          aria-label={`Remover ${provider.label}`}
                          onClick={() => setConfirmRemoveId(source)}
                          className="inline-flex min-h-8 items-center gap-1 rounded-lg border border-line bg-surface px-2.5 py-1 text-[11px] text-muted transition-colors hover:border-danger/40 hover:bg-danger/10 hover:text-danger disabled:opacity-40"
                        >
                          <Trash2 size={12} aria-hidden="true" />
                          <span>Remover</span>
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
