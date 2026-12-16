import { useState } from 'react';
import { Gamepad2, Search, X } from 'lucide-react';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import { filterConsolesBySources, useConsoles } from '../hooks/useCatalog';
import { useImageBundle } from '../hooks/useImageBundle';
import { useProviders } from '../hooks/useProviders';
import { ConsoleCard } from '../components/ConsoleCard';
import { button, EmptyState, ErrorState, LoadingState } from '../components/ui';
import { PageBackdrop } from '../components/PageBackdrop';
import { PageHeading } from '../components/PageHeading';
import { useLocale } from '../i18n';
import { useCatalogT } from '../i18n/catalog';
import { useLibrary } from '../store/useLibrary';

const popular = ['PlayStation 2', 'PlayStation', 'PlayStation 3', 'PlayStation Portable', 'Game Boy Advance', 'Nintendo DS', 'Nintendo 3DS', 'Nintendo 64', 'Super Nintendo Entertainment System', 'Nintendo GameCube', 'Nintendo Wii', 'Game Boy', 'Game Boy Color', 'Sega Genesis / Mega Drive', 'Sega Dreamcast', 'Xbox', 'Xbox 360'];

const brandFilters = [
  { id: 'all', label: null, pattern: null },
  { id: 'playstation', label: 'PlayStation', pattern: /playstation|\bps[1-5]?\b|psp|ps\s?vita/i },
  { id: 'nintendo', label: 'Nintendo', pattern: /nintendo|game\s?boy|famicom|\bwii\b|\bnes\b|\bsnes\b|gamecube|\bnds\b|\b3ds\b|\bgba\b/i },
  { id: 'sega', label: 'Sega', pattern: /sega|mega\s?drive|genesis|dreamcast|saturn|master\s?system|game\s?gear/i },
  { id: 'xbox', label: 'Xbox', pattern: /xbox/i },
  { id: 'atari', label: 'Atari', pattern: /atari/i },
] as const;

export function ConsolesPage() {
  const t = useCatalogT();
  const locale = useLocale();
  const catalog = useConsoles();
  useProviders();
  const enabledSources = useLibrary((s) => s.preferences.enabledSources);
  const knownSources = useLibrary((s) => s.preferences.knownSources);
  const [search, setSearch] = useState('');
  const [brand, setBrand] = useState<(typeof brandFilters)[number]['id']>('all');
  const activePattern = brandFilters.find((item) => item.id === brand)?.pattern ?? null;
  const normalizedSearch = search.trim().toLocaleLowerCase();
  const hasImage = (entry: { image?: string | null }) => Boolean(entry.image?.trim());
  const availableConsoles = filterConsolesBySources(
    catalog.data?.consoles,
    knownSources !== undefined ? enabledSources : null,
  );
  const entries = [...availableConsoles].sort((a, b) => {
    const rank = (name: string) => { const index = popular.indexOf(name); return index < 0 ? popular.length : index; };
    return rank(a.name) - rank(b.name) || Number(hasImage(b)) - Number(hasImage(a)) || a.name.localeCompare(b.name, locale);
  }).filter((entry) => {
    const matchesSearch =
      !normalizedSearch ||
      entry.name.toLocaleLowerCase().includes(normalizedSearch) ||
      entry.correlative_names.some((name) => name.toLocaleLowerCase().includes(normalizedSearch));
    const matchesBrand = !activePattern || activePattern.test(entry.name) || entry.correlative_names.some((name) => activePattern.test(name));
    return matchesSearch && matchesBrand;
  });
  const logoBundle = useImageBundle(
    entries.flatMap((entry) => (entry.image?.trim() ? [{ url: entry.image.trim(), width: 360 }] : [])).slice(0, 24),
  );

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageBackdrop src={definitiveWallpaperUrl} />
      <PageHeading
        eyebrow={t('consoles.eyebrow')}
        title={t('consoles.title')}
        description={t('consoles.description')}
        icon={Gamepad2}
        palette="orange"
        translucent
      >
        {catalog.data && (
          <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[10px] font-medium text-muted sm:px-3 sm:py-1.5 sm:text-[11px]">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-brand-orange" />
            <strong className="font-semibold tabular-nums text-ink">{entries.length}</strong> {entries.length === 1 ? t('home.stats.consoleSingular') : t('home.stats.consolePlural')}
          </span>
        )}
      </PageHeading>

      <div className="retro-rise retro-glass flex flex-col gap-2.5 rounded-2xl border p-2.5 shadow-xl sm:flex-row sm:items-center sm:justify-between sm:p-3" style={{ '--stagger': 1 } as import('react').CSSProperties}>
        <label className="retro-glass-subtle flex h-9 w-full items-center gap-2.5 rounded-[10px] border px-3 transition-colors duration-150 focus-within:border-accent focus-within:ring-1 focus-within:ring-accent sm:max-w-[320px]">
          <Search size={14} className="shrink-0 text-muted" />
          <input
            aria-label={t('consoles.searchAria')}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder={t('consoles.searchPlaceholder')}
            className="min-w-0 flex-1 bg-transparent text-xs text-ink outline-none placeholder:text-muted sm:text-sm"
          />
          {search && (
            <button
              type="button"
              aria-label={t('consoles.clearSearchAria')}
              onClick={() => setSearch('')}
              className="rounded-md p-1 text-muted transition-colors hover:bg-hover hover:text-ink"
            >
              <X size={13} />
            </button>
          )}
        </label>
        <div role="group" aria-label={t('consoles.brandFilterAria')} className="flex gap-1.5 overflow-x-auto pb-0.5 sm:pb-0">
          {brandFilters.map((item) => {
            const active = brand === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-pressed={active}
                onClick={() => setBrand(item.id)}
                className={`shrink-0 rounded-lg border px-2.5 py-1.5 text-[11px] font-medium transition-colors ${active ? 'retro-glass border-brand-orange/45 bg-brand-orange/20 text-ink shadow-xs' : 'retro-glass-interactive text-muted hover:text-ink'}`}
              >
                {item.label ?? t('consoles.brandAll')}
              </button>
            );
          })}
        </div>
      </div>

      {catalog.isPending && <LoadingState label={t('consoles.loading')} />}
      {catalog.error && <ErrorState message={catalog.error.message} loading={catalog.isFetching} retry={() => void catalog.refetch()} />}
      {catalog.data && (
        <>
          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 sm:gap-3.5 lg:grid-cols-4 xl:grid-cols-5 min-[1600px]:grid-cols-6">
            {entries.map((entry, index) => (
              <ConsoleCard
                key={entry.name}
                console={entry}
                resolvedImage={logoBundle.get(entry.image, 360).src}
                stagger={index}
              />
            ))}
          </div>
          {!entries.length && (
            <EmptyState
              icon={Gamepad2}
              title={t('consoles.emptyTitle')}
              description={t('consoles.emptyDescription')}
            >
              {(search || brand !== 'all') && (
                <button type="button" className={button} onClick={() => { setSearch(''); setBrand('all'); }}>
                  {t('consoles.clearFilters')}
                </button>
              )}
            </EmptyState>
          )}
        </>
      )}
    </div>
  );
}
