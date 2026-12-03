import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { InstalledGameView } from './InstalledGamePage';
import type { InstalledGameManifest } from '../types/contracts';

describe('InstalledGamePage', () => {
  it('renders retrorb.json metadata and shows Jogar CTA instead of Ver arquivos', () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    const manifest: InstalledGameManifest = {
      schema_version: 1,
      code: 'RO1-testfirered01',
      console: 'Game Boy Advance',
      source: 'romsfun',
      source_label: 'RomsFun',
      game_url: 'https://romsfun.com/roms/game-boy-advance/pokemon-firered.html',
      file_index: 0,
      title: 'Pokémon FireRed Version',
      installed_at: '2026-12-03T10:00:00Z',
      updated_at: '2026-12-03T10:00:00Z',
      install_dir: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01',
      primary_file: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01/Pokemon FireRed.zip',
      files: [
        {
          filename: 'Pokemon FireRed.zip',
          path: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01/Pokemon FireRed.zip',
          size_bytes: 16_777_216,
          size_label: '16 MB',
          downloaded_at: '2026-12-03T10:00:00Z',
        },
      ],
      metadata: {
        name: 'Pokémon FireRed Version',
        description: 'Classic Kanto adventure.',
        developer: 'Game Freak',
        publisher: 'Nintendo',
        release_date: '2004-09-07',
        genres: ['Role-Playing'],
        stars_rate: 4.8,
        reviews_count: 1200,
        size: '16 MB',
      },
      images: {
        box_3d: {
          url: 'https://images.launchbox-app.com/firered-box-3d.png',
          cache_key: 'https://images.launchbox-app.com/firered-box-3d.png|w=720',
        },
        clear_logo: {
          url: 'https://images.launchbox-app.com/firered-logo.png',
          cache_key: 'https://images.launchbox-app.com/firered-logo.png|w=720',
        },
        screenshots: [
          {
            url: 'https://images.launchbox-app.com/shot1.png',
            cache_key: 'https://images.launchbox-app.com/shot1.png|w=720',
          },
        ],
      },
    };

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(
          MemoryRouter,
          null,
          createElement(InstalledGameView, { manifest }),
        ),
      ),
    );

    expect(html).toContain('Pokémon FireRed Version');
    expect(html).toContain('Jogar');
    expect(html).not.toContain('Ver arquivos');
    expect(html).toContain('RO1-testfirered01');
    expect(html).toContain('Game Freak');
    expect(html).toContain('Capturas de tela');
  });
});
