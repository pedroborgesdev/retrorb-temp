import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import { useLibrary } from '../store/useLibrary';
import { GamePage } from './GamePage';

describe('GamePage grouped mode', () => {
  afterEach(() => {
    useLibrary.setState(useLibrary.getInitialState());
  });

  it('removes all first-provider metadata references in grouped mode while showing LaunchBox and neutral provider status', () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(PROVIDERS_QUERY_KEY, {
      providers: [
        { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
        { id: 'vimm_flaresolverr', label: "Vimm's Lair", domain: 'vimm.net', palette: 'blue', texture: 'grid', enabled_by_default: true },
      ],
      import_dir: '/tmp/plugins',
      source_files: {},
    });
    queryClient.setQueryData(['launchbox-game', 'Super Mario 64', 'Nintendo 64', 101], {
      found: true,
      game: {
        name: 'Super Mario 64',
        description: 'Canonical LaunchBox overview.',
        release_date: '1996-09-29',
        reviews_count: 320,
        stars_rate: 4.7,
        publisher: 'Nintendo',
        developer: 'Nintendo EAD',
        regions: ['North America'],
        icon: 'https://images.launchbox-app.com/sm64.jpg',
        screenshots: [],
        downloads: null,
        launchbox_id: 101,
        metadata_source: 'launchbox',
      },
    });

    const initialEntries = [
      {
        pathname: '/game',
        search: '?source=romsfun&url=https%3A%2F%2Fromsfun.com%2Fsm64.html',
        state: {
          canonicalQuery: 'Super Mario 64',
          launchboxId: 101,
          item: {
            title: 'Super Mario 64',
            url: 'https://romsfun.com/sm64.html',
            icon: 'https://images.launchbox-app.com/sm64.jpg',
            console: 'Nintendo 64',
            size: '8 MB',
            downloads: 9999,
          },
          groupedVariants: [
            {
              original_title: 'Super Mario 64 (USA)',
              provider: 'romsfun',
              provider_label: 'RomsFun',
              url: 'https://romsfun.com/sm64.html',
              icon: null,
              console: 'Nintendo 64',
              size: '8 MB',
              downloads: 9999,
            },
            {
              original_title: 'Super Mario 64 (USA)',
              provider: 'vimm_flaresolverr',
              provider_label: "Vimm's Lair",
              url: 'https://vimm.net/vault/2842',
              icon: null,
              console: 'Nintendo 64',
              size: '8 MB',
              downloads: null,
            },
          ],
        },
      },
    ];

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(
          MemoryRouter,
          { initialEntries },
          createElement(Routes, null, createElement(Route, { path: '/game', element: createElement(GamePage) })),
        ),
      ),
    );

    expect(html).toContain('Super Mario 64');
    expect(html).toContain('Canonical LaunchBox overview.');
    expect(html).toContain('>LaunchBox<');
    expect(html).toContain('gamesdb.launchbox-app.com%2FResources%2FImages%2Flogo.png');
    expect(html).toContain('Nintendo EAD');

    // Breadcrumb, hero pill, and Details table must NOT single out the first provider (RomsFun).
    const statusBarIdx = html.indexOf('<section aria-label="Provider status"');
    expect(statusBarIdx).toBeGreaterThan(-1);
    const aboveStatusBar = html.slice(0, statusBarIdx);
    expect(aboveStatusBar).not.toContain('RomsFun');
    expect(aboveStatusBar).not.toContain('9,999');

    // Both grouped providers appear equally in the neutral ProviderStatusBar.
    const statusBarSection = html.slice(statusBarIdx);
    expect(statusBarSection).toContain('RomsFun');
    expect(statusBarSection).toContain('Vimm&#x27;s Lair');
  });

  it('exhibits console returned by game details on direct ROM code navigation without location state', () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(PROVIDERS_QUERY_KEY, {
      providers: [
        { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
      ],
      import_dir: '/tmp/plugins',
      source_files: {},
    });
    const gameUrl = 'https://romsfun.com/roms/playstation-2/downhill-domination.html';
    queryClient.setQueryData(['game', 'romsfun', gameUrl, null, null, null], {
      source: 'romsfun',
      label: 'RomsFun',
      game: {
        name: 'Downhill Domination',
        console: 'PlayStation 2',
        description: 'Downhill mountain bike racing.',
        release_date: '2003',
        reviews_count: 15,
        stars_rate: 4.5,
        publisher: 'Codemasters',
        regions: ['USA'],
        icon: 'https://romsfun.com/cover.jpg',
        screenshots: [],
        downloads: [],
      },
    });

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(
          MemoryRouter,
          { initialEntries: [`/game?source=romsfun&url=${encodeURIComponent(gameUrl)}&file=0`] },
          createElement(Routes, null, createElement(Route, { path: '/game', element: createElement(GamePage) })),
        ),
      ),
    );

    expect(html).toContain('Downhill Domination');
    expect(html).toContain('PlayStation 2');
    expect(html).not.toContain('Unknown console');
  });
});
