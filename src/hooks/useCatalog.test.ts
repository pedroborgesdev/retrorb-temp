import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  aggregateSourceQuery,
  buildCatalogQuerySpecs,
  useCatalog,
  type PageQuerySnapshot,
  type SourceQuery,
} from './useCatalog';
import { PROVIDERS_QUERY_KEY, useProviders, type ProvidersView } from './useProviders';
import { SourceMark } from '../components/SourceMark';
import { useLibrary, type LibraryState } from '../store/useLibrary';
import type { ProviderDescriptor, SourceSearchResult } from '../types/contracts';

const TEST_PROVIDERS: readonly ProviderDescriptor[] = [
  { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
  { id: 'romspure', label: 'RomsPure', domain: 'romspure.cc', palette: 'orange', texture: 'grid', enabled_by_default: true },
  { id: 'romsgames', label: 'RomsGames', domain: 'romsgames.net', palette: 'teal', texture: 'dots', enabled_by_default: true },
  { id: 'wowroms', label: 'WowRoms', domain: 'wowroms.com', palette: 'gold', texture: 'grid', enabled_by_default: true },
];

vi.mock('../store/useLibrary', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../store/useLibrary')>();
  const mockUseLibrary = Object.assign(
    <T,>(selector: (state: LibraryState) => T): T => selector(actual.useLibrary.getState()),
    actual.useLibrary,
  );
  return { ...actual, useLibrary: mockUseLibrary };
});

function makePageResult(
  page: number,
  urls: string[],
  hasNext = false,
): PageQuerySnapshot {
  const data: SourceSearchResult = {
    label: 'Provider',
    results: urls.map((url, idx) => ({
      title: `Game ${page}-${idx}`,
      url,
      icon: null,
      console: 'GBA',
      size: '8 MB',
      downloads: 100,
    })),
    error: null,
    pagination: { page, has_next: hasNext },
  };
  return {
    data,
    error: null,
    isPending: false,
    isFetching: false,
    isSuccess: true,
    refetch: vi.fn(async () => ({})),
  };
}

describe('useCatalog query plan and independent pagination', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    useLibrary.setState((s) => ({
      preferences: {
        ...s.preferences,
        enabledSources: ['romsfun', 'romspure', 'romsgames', 'wowroms', 'example_roms'],
        knownSources: ['romsfun', 'romspure', 'romsgames', 'wowroms', 'example_roms'],
      },
    }));
  });

  it('gera pares (source, page) independentes: avançar fonte A não altera nem avança fonte B', () => {
    const initialSpecs = buildCatalogQuerySpecs(['romsfun', 'example_roms'], {}, 'mario', '');
    expect(initialSpecs.map((s) => s.queryKey)).toEqual([
      ['search', 'romsfun', 'mario', '', 1],
      ['search', 'example_roms', 'mario', '', 1],
    ]);

    const afterAdvanceA = buildCatalogQuerySpecs(['romsfun', 'example_roms'], { romsfun: 2 }, 'mario', '');
    expect(afterAdvanceA.map((s) => s.queryKey)).toEqual([
      ['search', 'romsfun', 'mario', '', 1],
      ['search', 'romsfun', 'mario', '', 2],
      ['search', 'example_roms', 'mario', '', 1],
    ]);
  });

  it('deduplica itens por URL entre páginas e solicita próxima página somente para a fonte alvo', async () => {
    const onAdvancePage = vi.fn();
    const setUiPage = vi.fn();
    const aggregated = aggregateSourceQuery(
      'example_roms',
      [
        makePageResult(1, ['https://example.com/1', 'https://example.com/2'], true),
        makePageResult(2, ['https://example.com/2', 'https://example.com/3'], true),
      ],
      {
        enabled: true,
        uiPage: 1,
        setUiPage,
        onAdvancePage,
      },
    );

    expect(aggregated.items.map((item) => item.url)).toEqual([
      'https://example.com/1',
      'https://example.com/2',
      'https://example.com/3',
    ]);
    expect(aggregated.items.every((item) => item.source === 'example_roms')).toBe(true);
    expect(aggregated.hasNextPage).toBe(true);

    await aggregated.fetchNextPage();
    expect(onAdvancePage).toHaveBeenCalledTimes(1);
  });

  it('mapeia campos enriquecidos do LaunchBox de SearchResult para CatalogItem sem agrupamento', () => {
    const data: SourceSearchResult = {
      label: "Vimm's Lair",
      results: [
        {
          title: 'Super Mario 64',
          original_title: 'Super Mario 64 (USA)',
          url: 'https://vimm.net/vault/1234',
          icon: 'https://images.launchbox-app.com/sm64-cover.jpg',
          original_icon: null,
          console: 'Nintendo 64',
          size: '8 MB',
          downloads: null,
          launchbox_id: 101,
          stars_rate: 4.8,
          reviews_count: 320,
          metadata_source: 'launchbox',
        },
      ],
      error: null,
      pagination: { page: 1, has_next: false },
    };
    const aggregated = aggregateSourceQuery(
      'vimm_flaresolverr',
      [
        {
          data,
          error: null,
          isPending: false,
          isFetching: false,
          isSuccess: true,
          refetch: vi.fn(async () => ({})),
        },
      ],
      {
        enabled: true,
        uiPage: 1,
        setUiPage: vi.fn(),
        onAdvancePage: vi.fn(),
      },
    );

    expect(aggregated.items).toHaveLength(1);
    expect(aggregated.items[0]).toMatchObject({
      source: 'vimm_flaresolverr',
      title: 'Super Mario 64',
      originalTitle: 'Super Mario 64 (USA)',
      icon: 'https://images.launchbox-app.com/sm64-cover.jpg',
      originalIcon: null,
      launchboxId: 101,
      starsRate: 4.8,
      reviewsCount: 320,
      metadataSource: 'launchbox',
    });
  });

  it('muda de 4 para 5 fontes dinâmicas usando useQueries sem violar hooks nem perder cache', () => {
    const fourProviders: ProviderDescriptor[] = [...TEST_PROVIDERS];
    const fiveProviders: ProviderDescriptor[] = [
      ...fourProviders,
      { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'green', texture: 'grid', enabled_by_default: true },
    ];

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(PROVIDERS_QUERY_KEY, fourProviders);
    queryClient.setQueryData(['search', 'romsfun', 'zelda', '', 1], makePageResult(1, ['https://romsfun.com/zelda']).data);

    let captured: SourceQuery[] = [];
    function Probe({ selected }: { selected: string[] }) {
      captured = useCatalog('zelda', selected);
      return createElement('div', null, captured.map((q) => q.source).join(','));
    }

    const html4 = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(Probe, { selected: fourProviders.map((p) => p.id) }),
      ),
    );
    expect(html4).toContain('romsfun,romspure,romsgames,wowroms');
    expect(captured).toHaveLength(4);
    expect(captured[0].items[0]?.url).toBe('https://romsfun.com/zelda');

    // Adiciona a 5ª fonte dinamicamente no cache de /api/providers
    queryClient.setQueryData(PROVIDERS_QUERY_KEY, fiveProviders);
    queryClient.setQueryData(['search', 'example_roms', 'zelda', '', 1], makePageResult(1, ['https://example.com/zelda']).data);

    const html5 = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(Probe, { selected: fiveProviders.map((p) => p.id) }),
      ),
    );
    expect(html5).toContain('romsfun,romspure,romsgames,wowroms,example_roms');
    expect(captured).toHaveLength(5);
    // Cache da fonte existente foi preservado
    expect(captured[0].items[0]?.url).toBe('https://romsfun.com/zelda');
    expect(captured[4].source).toBe('example_roms');
    expect(captured[4].items[0]?.url).toBe('https://example.com/zelda');
  });

  it('inicia vazio em useProviders sem fallback hardcoded e renderiza marca textual para fonte dinâmica', () => {
    const offlineClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    let view: ProvidersView | null = null;
    function ProviderProbe() {
      view = useProviders();
      return createElement(SourceMark, { source: 'example_roms' });
    }

    const fallbackHtml = renderToStaticMarkup(
      createElement(QueryClientProvider, { client: offlineClient }, createElement(ProviderProbe)),
    );
    expect(view!.isDiscovered).toBe(false);
    expect(view!.providers).toEqual([]);
    expect(fallbackHtml).toContain('Example Roms');
    expect(fallbackHtml).not.toContain('<img');

    const discoveredClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    discoveredClient.setQueryData(PROVIDERS_QUERY_KEY, {
      providers: [
        ...TEST_PROVIDERS,
        { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'blue', texture: 'dots', enabled_by_default: true },
      ],
      import_dir: '/tmp/sources',
      source_files: { example_roms: 'example_roms.yaml' },
    });

    const discoveredHtml = renderToStaticMarkup(
      createElement(QueryClientProvider, { client: discoveredClient }, createElement(ProviderProbe)),
    );
    expect(view!.isDiscovered).toBe(true);
    expect(view!.isAvailable('example_roms')).toBe(true);
    expect(view!.importDir).toBe('/tmp/sources');
    expect(view!.sourceFiles.example_roms).toBe('example_roms.yaml');
    expect(view!.getThemeTokens('example_roms').dot).toBe('bg-brand-blue');
    expect(discoveredHtml).toContain('Example ROMs');
  });
});
