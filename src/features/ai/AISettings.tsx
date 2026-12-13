import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import { Download, LoaderCircle, Trash2 } from 'lucide-react';
import { localAIApi } from '../../api/localAI';
import { cacheApi } from '../../api/cache';
import { useLibrary } from '../../store/useLibrary';
import { button, primaryButton } from '../../components/ui';
import { Listbox } from '../../components/Listbox';
import { APIDescriptionSettings } from './APIDescriptionSettings';
import { AISettingRow as Setting, AIToggle } from './AISettingRow';
import { useAIT, reasonKey } from './i18n';
import { LOCAL_AI_STATUS_KEY, useLocalAIStatus } from './useDescriptionAI';

export function AISettings() {
  const t = useAIT();
  const preferences = useLibrary((s) => s.preferences);
  const set = useLibrary((s) => s.setPreferences);
  return <>
    <Setting title={t('engine')} description={t('engineDesc')}>
      <div role="group" aria-label={t('engine')} className="flex gap-2">
        {(['local', 'api'] as const).map((provider) => <button key={provider} type="button"
          aria-pressed={preferences.aiProvider === provider} onClick={() => set({ aiProvider: provider })}
          className={preferences.aiProvider === provider ? primaryButton : button}>{t(provider)}</button>)}
      </div>
    </Setting>
    <Setting title={t('automatic')} description={t('automaticDesc')}>
      <AIToggle label={t('automatic')} checked={preferences.aiAutoEnhance} onChange={(value) => set({ aiAutoEnhance: value })} />
    </Setting>
    {preferences.aiProvider === 'api' ? <APIDescriptionSettings /> : <LocalDescriptionSettings />}
  </>;
}

function LocalDescriptionSettings() {
  const t = useAIT();
  const preferences = useLibrary((s) => s.preferences);
  const set = useLibrary((s) => s.setPreferences);
  const queryClient = useQueryClient();
  const status = useLocalAIStatus();
  const settings = useMutation({ mutationFn: localAIApi.configure });
  const configure = settings.mutate;
  useEffect(() => {
    configure({ threads: preferences.localAIThreads, idle_seconds: preferences.localAIIdleSeconds, pause_while_gaming: preferences.localAIPauseWhileGaming });
  }, [configure, preferences.localAIThreads, preferences.localAIIdleSeconds, preferences.localAIPauseWhileGaming]);
  const action = useMutation({
    mutationFn: async (name: 'install' | 'stop' | 'uninstall' | 'cache') => {
      if (name === 'cache') { await cacheApi.clear('ai_desc'); return undefined; }
      return localAIApi[name]();
    },
    onSuccess: (data, name) => {
      if (name !== 'cache') queryClient.setQueryData(LOCAL_AI_STATUS_KEY, data);
      if (name === 'install' || name === 'uninstall' || name === 'cache') {
        void queryClient.invalidateQueries({ queryKey: ['ai-description'] });
      }
    },
  });
  const st = status.data;
  const busy = action.isPending;
  return <>
    <div className="space-y-3 border-b border-line py-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="text-sm font-semibold text-ink">SmolLM2 360M</h3>
          <p className="mt-1 text-[11px] text-muted">{t('localDesc')}</p>
        </div>
        <span role="status" className="font-mono text-xs text-accent">
          {st?.installing ? `${t('installing')} · ${st.progress}%` : st?.paused ? t('paused') : st?.running ? t('running') : st?.installed ? t('installed') : t('notInstalled')}
        </span>
      </div>
      {st?.installing && <progress aria-label={t('installing')} max={100} value={st.progress} className="h-2 w-full accent-accent" />}
      <p className="max-w-xl text-xs leading-5 text-muted">{t('offline')}</p>
      {st && !st.hardware.compatible && <p className="text-xs text-muted">{t(reasonKey(st.hardware.reason))}</p>}
      {(status.error || action.error || settings.error || st?.error) && <p role="alert" className="text-xs text-danger">{status.error?.message || action.error?.message || settings.error?.message || st?.error}</p>}
      <div className="flex flex-wrap gap-2">
        {!st?.installed && !st?.installing && <button type="button" className={primaryButton} disabled={busy || !st?.hardware.compatible} onClick={() => action.mutate('install')}>
          {busy ? <LoaderCircle size={13} className="animate-spin" /> : <Download size={13} />} {t('install')}
        </button>}
        {st?.running && <button type="button" className={button} disabled={busy} onClick={() => action.mutate('stop')}>{t('stop')}</button>}
        {(st?.installed || st?.installing) && <button type="button" className={button} disabled={busy} onClick={() => action.mutate('uninstall')}>
          <Trash2 size={13} /> {t(st.installing ? 'cancel' : 'remove')}
        </button>}
        <button type="button" className={button} disabled={busy} onClick={() => action.mutate('cache')}>{t('cache')}</button>
      </div>
    </div>
    <Setting title={t('pause')} description={t('pauseDesc')}>
      <AIToggle label={t('pause')} checked={preferences.localAIPauseWhileGaming} onChange={(value) => set({ localAIPauseWhileGaming: value })} />
    </Setting>
    <Setting title={t('threads')} description={t('threadsDesc')}>
      <Listbox ariaLabel={t('threads')} value={String(preferences.localAIThreads)} className="w-28" onChange={(value) => set({ localAIThreads: Number(value) })}
        options={[1, 2, 4, 8].map((threads) => ({ value: String(threads), label: String(threads), disabled: Boolean(st && threads > st.hardware.cpus) }))} />
    </Setting>
    <Setting title={t('idle')} description={t('idleDesc')}>
      <Listbox ariaLabel={t('idle')} value={String(preferences.localAIIdleSeconds)} className="w-40" onChange={(value) => set({ localAIIdleSeconds: Number(value) })}
        options={[5, 15, 30, 60, 120, 300].map((seconds) => ({ value: String(seconds), label: t('seconds', { value: seconds }) }))} />
    </Setting>
  </>;
}
