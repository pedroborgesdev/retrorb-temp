import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, ArrowRight, Bot, Check, Download, LoaderCircle, ShieldCheck, Sparkles } from 'lucide-react';
import { resourcesApi, type ResourceOperationProgress } from '../../api/resources';
import { localAIApi } from '../../api/localAI';
import { desktopApi } from '../../api/desktop';
import { LOCAL_AI_STATUS_KEY } from '../ai/useDescriptionAI';
import { useLibrary } from '../../store/useLibrary';
import { button, primaryButton } from '../../components/ui';
import { useCoreT } from '../../i18n/core';
import { ResourceProgress } from './ResourceProgress';
import { invalidateLaunchboxQueries } from './invalidateLaunchbox';
import { useOnboardingT } from './onboardingI18n';
import { useTitlebarVisible } from '../../components/WindowChrome';

type SetupResource = 'launchbox' | 'clamav' | 'flare' | 'ai';
type Page = 'welcome' | 'terms' | 'resources' | 'install' | 'ready';

function InstalledBadge({ label }: { label: string }) {
  return <span className="inline-flex items-center gap-1 rounded-full border border-success/35 bg-success/10 px-2 py-0.5 text-[10px] font-semibold text-success"><Check size={11} aria-hidden="true" />{label}</span>;
}

export function ResourceSetup() {
  const t = useCoreT();
  const titlebarVisible = useTitlebarVisible();
  const o = useOnboardingT();
  const queryClient = useQueryClient();
  const complete = useLibrary((s) => s.preferences.resourceSetupComplete);
  const setPreferences = useLibrary((s) => s.setPreferences);
  const [page, setPage] = useState<Page>('welcome');
  const [accepted, setAccepted] = useState(false);
  const [installFlare, setInstallFlare] = useState(false);
  const [installClam, setInstallClam] = useState(false);
  const [installAI, setInstallAI] = useState(false);
  const [active, setActive] = useState<SetupResource | null>(null);
  const [progress, setProgress] = useState<Partial<Record<SetupResource, ResourceOperationProgress>>>({});
  const [completed, setCompleted] = useState<SetupResource[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [completedThisSession, setCompletedThisSession] = useState(false);
  const launchbox = useQuery({ queryKey: ['resource', 'launchbox'], queryFn: ({ signal }) => resourcesApi.launchboxStatus(signal), enabled: desktopApi.available, retry: false });
  const needsSetup = !completedThisSession && (page !== 'welcome' || import.meta.env.VITE_ALWAYS_ONBOARDING || !complete || (!launchbox.isLoading && !launchbox.error && launchbox.data?.ready === false));
  const clam = useQuery({ queryKey: ['resource', 'clamav'], queryFn: ({ signal }) => resourcesApi.clamAVStatus(signal), enabled: desktopApi.available && needsSetup, retry: false });
  const flare = useQuery({ queryKey: ['resource', 'flaresolverr'], queryFn: ({ signal }) => resourcesApi.flareSolverrStatus(signal), enabled: desktopApi.available && needsSetup, retry: false });
  const ai = useQuery({ queryKey: LOCAL_AI_STATUS_KEY, queryFn: ({ signal }) => localAIApi.status(signal), enabled: desktopApi.available && needsSetup, retry: false });

  if (!needsSetup || !desktopApi.available) return null;

  const report = (resource: SetupResource) => (value: ResourceOperationProgress) => setProgress((previous) => ({ ...previous, [resource]: value }));
  const markDone = (resource: SetupResource) => setCompleted((previous) => previous.includes(resource) ? previous : [...previous, resource]);
  const hasPendingDownloads = !launchbox.data?.ready
    || (installClam && !clam.data?.installed)
    || (installFlare && !flare.data?.installed)
    || (installAI && !ai.data?.installed);
  const proceedFromResources = () => {
    if (hasPendingDownloads) void install();
    else setPage('ready');
  };
  const install = async () => {
    setPage('install');
    setError(null);
    try {
      setActive('launchbox');
      if (!(await resourcesApi.launchboxStatus()).ready) {
        await resourcesApi.refreshLaunchbox(false, report('launchbox'));
        await invalidateLaunchboxQueries(queryClient);
        await queryClient.invalidateQueries({ queryKey: ['resource', 'launchbox'] });
        if (!(await resourcesApi.launchboxStatus()).ready) throw new Error(t('resources.launchboxNotReady'));
      }
      markDone('launchbox');
      if (installClam) {
        setActive('clamav');
        if (!(await resourcesApi.clamAVStatus()).installed) await resourcesApi.installClamAV(report('clamav'));
        await Promise.all([queryClient.invalidateQueries({ queryKey: ['resource', 'clamav'] }), queryClient.invalidateQueries({ queryKey: ['resource', 'antivirus'] })]);
        markDone('clamav');
      }
      if (installFlare) {
        setActive('flare');
        if (!(await resourcesApi.flareSolverrStatus()).installed) await resourcesApi.installFlareSolverr(report('flare'));
        await queryClient.invalidateQueries({ queryKey: ['resource', 'flaresolverr'] });
        markDone('flare');
      }
      if (installAI) {
        setActive('ai');
        let status = await localAIApi.status();
        if (!status.installed && !status.installing) status = await localAIApi.install();
        while (status.installing) {
          report('ai')({ stage: 'download', percent: Math.max(0, Math.min(100, status.progress)) });
          await new Promise((resolve) => setTimeout(resolve, 1000));
          status = await localAIApi.status();
          queryClient.setQueryData(LOCAL_AI_STATUS_KEY, status);
        }
        if (!status.installed) throw new Error(status.error || o('failed'));
        queryClient.setQueryData(LOCAL_AI_STATUS_KEY, status);
        setPreferences({ aiProvider: 'local' });
        await queryClient.invalidateQueries({ queryKey: ['ai-description'] });
        markDone('ai');
      }
      setPage('ready');
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('resources.setupFailed'));
    } finally {
      setActive(null);
    }
  };
  const finish = () => {
    setPreferences({ resourceSetupComplete: true });
    setCompletedThisSession(true);
  };
  const pages: Page[] = ['welcome', 'terms', 'resources', 'install', 'ready'];
  const resourceList: { id: SetupResource; title: string }[] = [
    { id: 'launchbox', title: 'LaunchBox' },
    ...(installClam ? [{ id: 'clamav' as const, title: 'ClamAV' }] : []),
    ...(installFlare ? [{ id: 'flare' as const, title: 'FlareSolverr' }] : []),
    ...(installAI ? [{ id: 'ai' as const, title: o('ai') }] : []),
  ];
  const title = page === 'welcome' ? o('welcome') : page === 'terms' ? o('terms') : page === 'resources' ? o('choose') : page === 'install' ? o('installing') : o('done');
  return <div className={`fixed inset-x-0 bottom-0 z-100 flex items-center justify-center bg-black/80 p-4 ${titlebarVisible ? 'top-9' : 'top-0'}`}>
    <section role="dialog" aria-modal="true" aria-labelledby="resource-setup-title" className={`retro-glass-strong relative flex w-full max-w-2xl flex-col overflow-hidden rounded-[18px] border p-5 text-ink shadow-xl sm:p-8 ${titlebarVisible ? 'h-[min(720px,calc(100dvh-4.25rem))]' : 'h-[min(720px,calc(100dvh-2rem))]'}`}>
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-0.75 bg-brand-orange" />
      <div className="flex items-center justify-between gap-3"><p className="font-mono text-[10px] font-semibold uppercase tracking-[0.18em] text-accent">Retrorb · {t('resources.setupEyebrow')}</p><span className="text-[10px] text-muted">{o('step', { current: pages.indexOf(page) + 1 })}</span></div>
      <div className="mt-3 flex gap-1.5" aria-hidden="true">{pages.map((item, index) => <div key={item} className={`h-1 flex-1 rounded-full ${index <= pages.indexOf(page) ? 'bg-accent' : 'bg-inset'}`} />)}</div>
      <div className="min-h-0 flex-1 overflow-y-auto">
      <div key={page} className="retro-rise">
      <h1 id="resource-setup-title" className="mt-5 font-display text-2xl font-semibold tracking-tight text-ink sm:text-3xl">{title}</h1>
      {page === 'welcome' && <><div className="mt-6 flex size-14 items-center justify-center rounded-2xl bg-accent/15 text-accent"><Sparkles size={26} /></div><p className="mt-4 max-w-xl text-sm leading-6 text-muted">{o('welcomeText')}</p></>}
      {page === 'terms' && <><p className="mt-2 text-xs text-muted">{o('termsIntro')}</p><div className="retro-glass-subtle mt-4 max-h-[42vh] space-y-3 overflow-y-auto rounded-xl border p-4 text-xs leading-6 text-muted" tabIndex={0}><p>{o('termsContent')}</p><p>{o('termsThird')}</p><p>{o('termsLiability')}</p></div><label className="mt-4 flex cursor-pointer items-start gap-2 text-xs leading-5 text-ink"><input type="checkbox" checked={accepted} onChange={(event) => setAccepted(event.currentTarget.checked)} className="mt-0.5 size-4 shrink-0 accent-accent" />{o('termsAccept')}</label></>}
      {page === 'resources' && <><p className="mt-2 text-xs leading-5 text-muted">{o('chooseText')}</p>
        {launchbox.error && <div role="alert" className="mt-4 text-xs text-danger">{launchbox.error.message} <button type="button" className="underline" onClick={() => void launchbox.refetch()}>{t('ui.retry')}</button></div>}
        <div className="mt-5 max-h-[50vh] space-y-2 overflow-y-auto pr-1">
          <div className={`retro-glass-subtle flex items-start gap-3 rounded-xl border p-3 ${launchbox.data?.ready ? 'border-success/35 bg-success/5' : 'border-accent/35'}`}><Check size={17} className="mt-1 shrink-0 text-accent" /><div><div className="flex flex-wrap items-center gap-2"><h2 className="text-sm font-semibold text-ink">LaunchBox</h2><span className="text-xs text-accent">{t('resources.required')}</span>{launchbox.data?.ready && <InstalledBadge label={t('resources.installed')} />}</div><p className="mt-1 text-xs leading-5 text-muted">{t('resources.setupLaunchboxDesc')}</p>{!launchbox.data?.ready && <p className="mt-1 text-[10px] text-muted">{launchbox.isLoading ? t('resources.checking') : t('resources.launchboxSize')}</p>}</div></div>
          <label className={`flex items-start gap-3 rounded-xl border p-3 ${clam.data?.installed ? 'retro-glass-subtle cursor-default border-success/35 bg-success/5' : 'retro-glass-interactive cursor-pointer'}`}><input type="checkbox" checked={Boolean(clam.data?.installed) || installClam} onChange={(event) => setInstallClam(event.currentTarget.checked)} disabled={clam.data?.installed} className="mt-1 size-4 shrink-0 accent-accent" /><ShieldCheck size={17} className="mt-1 shrink-0 text-success" /><span><span className="flex flex-wrap items-center gap-2"><span className="text-sm font-semibold text-ink">ClamAV</span>{clam.data?.installed ? <InstalledBadge label={t(clam.data.active ? 'resources.installed' : 'resources.installedInactive')} /> : <span className="text-xs text-muted">{t('resources.optional')}</span>}</span><span className="mt-1 block text-xs leading-5 text-muted">{t('resources.clamavDesc')}</span></span></label>
          <label className={`flex items-start gap-3 rounded-xl border p-3 ${flare.data?.installed ? 'retro-glass-subtle cursor-default border-success/35 bg-success/5' : 'retro-glass-interactive cursor-pointer'}`}><input type="checkbox" checked={Boolean(flare.data?.installed) || installFlare} onChange={(event) => setInstallFlare(event.currentTarget.checked)} disabled={flare.data?.installed} className="mt-1 size-4 shrink-0 accent-accent" /><Download size={17} className="mt-1 shrink-0 text-accent" /><span><span className="flex flex-wrap items-center gap-2"><span className="text-sm font-semibold text-ink">FlareSolverr</span>{flare.data?.installed ? <InstalledBadge label={t('resources.installed')} /> : <span className="text-xs text-muted">{t('resources.optional')}</span>}</span><span className="mt-1 block text-xs leading-5 text-muted">{t('resources.flareDesc')} {t('resources.flareSizeWarning')}</span></span></label>
          <label className={`flex items-start gap-3 rounded-xl border p-3 ${ai.data?.installed ? 'retro-glass-subtle cursor-default' : ai.data?.hardware.compatible ? 'retro-glass-interactive cursor-pointer' : 'retro-glass-subtle cursor-not-allowed'} ${ai.data?.installed ? 'border-success/35 bg-success/5' : ''}`}><input type="checkbox" checked={Boolean(ai.data?.installed) || installAI} onChange={(event) => setInstallAI(event.currentTarget.checked)} disabled={ai.data?.installed || !ai.data?.hardware.compatible} className="mt-1 size-4 shrink-0 accent-accent" /><Bot size={17} className="mt-1 shrink-0 text-accent" /><span><span className="flex flex-wrap items-center gap-2"><span className="text-sm font-semibold text-ink">{o('ai')}</span>{ai.data?.installed ? <InstalledBadge label={t('resources.installed')} /> : <span className="text-xs text-muted">{t('resources.optional')}</span>}</span><span className="mt-1 block text-xs leading-5 text-muted">{ai.data?.installed ? o('aiInstalledHint') : o('aiDesc')}</span>{ai.data && !ai.data.hardware.compatible && <span className="mt-1 block text-xs text-danger">{o('incompatible')}</span>}{ai.error && <span role="alert" className="mt-1 block text-xs text-danger">{ai.error.message} <button type="button" className="underline" onClick={(event) => { event.preventDefault(); void ai.refetch(); }}>{t('ui.retry')}</button></span>}</span></label>
        </div></>}
      {page === 'install' && <><p className="mt-2 text-xs leading-5 text-muted">{o('installingText')}</p><div className="mt-5 space-y-3">{resourceList.map(({ id, title: name }) => <div key={id} className="retro-glass-subtle rounded-xl border p-3"><div className="flex justify-between gap-3 text-xs"><span className="font-semibold text-ink">{name}</span><span className="text-muted">{completed.includes(id) ? o('completed') : active === id ? <LoaderCircle size={14} className="animate-spin text-accent" /> : o('pending')}</span></div>{active === id && progress[id] && <ResourceProgress title={name} progress={progress[id]!} />}</div>)}</div>{error && <p role="alert" className="mt-4 text-xs text-danger">{error}</p>}</>}
      {page === 'ready' && <><div className="mt-6 flex size-14 items-center justify-center rounded-2xl bg-success/15 text-success"><Check size={28} /></div><p className="mt-4 text-sm leading-6 text-muted">{o('doneText')}</p></>}
      </div>
      </div>
      <div className="mt-6 flex shrink-0 items-center justify-between gap-3">
        {(page === 'terms' || page === 'resources' || (page === 'install' && error)) ? <button type="button" className={button} onClick={() => setPage(page === 'terms' ? 'welcome' : page === 'resources' ? 'terms' : 'resources')}><ArrowLeft size={14} />{o('back')}</button> : <span />}
        {page === 'welcome' && <button type="button" className={primaryButton} onClick={() => setPage('terms')}>{o('next')}<ArrowRight size={14} /></button>}
        {page === 'terms' && <button type="button" className={primaryButton} disabled={!accepted} onClick={() => setPage('resources')}>{o('next')}<ArrowRight size={14} /></button>}
        {page === 'resources' && <button type="button" className={primaryButton} disabled={launchbox.isLoading || Boolean(launchbox.error) || clam.isLoading || flare.isLoading || ai.isLoading} onClick={proceedFromResources}>{o('next')}<ArrowRight size={14} /></button>}
        {page === 'install' && error && <button type="button" className={primaryButton} onClick={() => void install()}>{o('retry')}</button>}
        {page === 'ready' && <button type="button" className={primaryButton} onClick={finish}>{o('start')}<ArrowRight size={14} /></button>}
      </div>
    </section>
  </div>;
}
