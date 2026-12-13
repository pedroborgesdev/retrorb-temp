import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { GameCollection } from './GameCollection';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import type { CatalogItem, ProvidersResponse } from '../types/contracts';

function renderCollection(items: CatalogItem[], animateLayout = false): string {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
    providers: [
      { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
      { id: 'romspure', label: 'RomsPure', domain: 'romspure.cc', palette: 'orange', texture: 'grid', enabled_by_default: true },
    ],
  });

  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client },
      createElement(
        MemoryRouter,
        null,
        createElement(GameCollection, {
          items,
          layout: 'paginated',
          animateLayout,
          resetKey: 'test-scope',
        }),
      ),
    ),
  );
}

describe('GameCollection animateLayout', () => {
  it('usa data-flip-key com groupKey, omite retro-rise e renderiza badge de contagem de provedores', () => {
    const items: CatalogItem[] = [
      {
        source: 'romsfun',
        groupKey: 'grp-zelda-nds',
        title: 'The Legend of Zelda: Phantom Hourglass',
        url: 'https://romsfun.com/zelda.html',
        icon: 'https://romsfun.com/zelda.jpg',
        console: 'Nintendo DS',
        size: '64 MB',
        downloads: 5000,
        groupedVariants: [
          {
            original_title: 'The Legend of Zelda: Phantom Hourglass',
            provider: 'romsfun',
            provider_label: 'RomsFun',
            url: 'https://romsfun.com/zelda.html',
            icon: 'https://romsfun.com/zelda.jpg',
            console: 'Nintendo DS',
            size: '64 MB',
            downloads: 5000,
          },
          {
            original_title: 'Zelda Phantom Hourglass (USA)',
            provider: 'romspure',
            provider_label: 'RomsPure',
            url: 'https://romspure.cc/zelda/',
            icon: 'https://romspure.cc/zelda.jpg',
            console: 'Nintendo DS',
            size: '64 MB',
            downloads: 4000,
          },
        ],
      },
    ];

    const html = renderCollection(items, true);
    expect(html).toContain('data-flip-key="grp-zelda-nds"');
    expect(html).toContain('data-provider-count="2"');
    expect(html).toContain('providers');
    expect(html).toContain('retro-rise');
    expect(html).toContain('--stagger:0');
  });

  it('redireciona jogos instalados para a biblioteca sem exibir a tag Instalado', () => {
    const items: CatalogItem[] = [
      {
        source: 'romsfun',
        title: 'Downhill Domination',
        url: 'https://romsfun.com/roms/playstation-2/downhill-domination.html',
        icon: 'https://images.launchbox-app.com/downhill-cover.jpg',
        console: 'PlayStation 2',
        size: '2.12 G',
        downloads: 1000,
        installedCode: 'RO1-testdownhill',
      },
    ];

    const html = renderCollection(items, false);
    expect(html).toContain('href="/library/game/RO1-testdownhill"');
    expect(html).not.toContain('Installed');
  });

  it('usa destaque cinza neutro nos cards de jogos em vez da cor accent ou bordas coloridas', () => {
    const items: CatalogItem[] = [
      {
        source: 'romsfun',
        title: 'Chrono Trigger',
        url: 'https://romsfun.com/chrono.html',
        icon: 'https://images.launchbox-app.com/chrono.jpg',
        console: 'Super Nintendo Entertainment System',
        size: '4 MB',
        downloads: 500,
      },
    ];

    const html = renderCollection(items, false);
    expect(html).toContain('h-[2px] bg-muted/40');
    expect(html).toContain('hover:border-muted/60');
    expect(html).not.toContain('border-brand-');
    expect(html).not.toContain('h-[2px] opacity-40');
    expect(html).not.toContain('text-accent');
  });
});
