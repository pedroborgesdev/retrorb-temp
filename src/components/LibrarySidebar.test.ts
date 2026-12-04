import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { INSTALLED_GAMES_QUERY_KEY } from '../hooks/useInstalledGames';
import type { InstalledGameManifest } from '../types/contracts';
import {
  filterLibraryGames,
  groupLibraryByConsole,
  LibrarySidebar,
  sortLibraryAlphabetical,
} from './LibrarySidebar';

function sampleGame(code: string, title: string, consoleName: string): InstalledGameManifest {
  return {
    schema_version: 1,
    code,
    console: consoleName,
    source: 'romsfun',
    source_label: 'RomsFun',
    game_url: `https://romsfun.com/roms/${code}.html`,
    file_index: 0,
    title,
    installed_at: '2026-12-03T10:00:00Z',
    updated_at: '2026-12-03T10:00:00Z',
    install_dir: `/tmp/ROMS/${consoleName}/${code}`,
    primary_file: `/tmp/ROMS/${consoleName}/${code}/rom.zip`,
    files: [
      {
        filename: 'rom.zip',
        path: `/tmp/ROMS/${consoleName}/${code}/rom.zip`,
        size_bytes: 1024,
        downloaded_at: '2026-12-03T10:00:00Z',
      },
    ],
    metadata: {},
    images: {
      icon: {
        url: `https://images.launchbox-app.com/${code}-icon.jpg`,
        cache_key: `https://images.launchbox-app.com/${code}-icon.jpg|w=360`,
      },
    },
  };
}

describe('LibrarySidebar', () => {
  it('renders installed games list with icon, name, search, console filter, and sort controls without Add button', () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const games = [
      sampleGame('RO1-zelda01', 'The Legend of Zelda: The Minish Cap', 'Game Boy Advance'),
      sampleGame('RO1-mario01', 'Super Mario 64', 'Nintendo 64'),
      sampleGame('RO1-alttp01', 'A Link to the Past', 'Super Nintendo Entertainment System'),
    ];
    client.setQueryData(INSTALLED_GAMES_QUERY_KEY, { roms_dir: '/tmp/ROMS', games });

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(
          MemoryRouter,
          { initialEntries: ['/library/game/RO1-mario01'] },
          createElement(LibrarySidebar),
        ),
      ),
    );

    expect(html).toContain('aria-label="Pesquisar jogos instalados"');
    expect(html).toContain('aria-label="Filtrar por console"');
    expect(html).toContain('Alfabética');
    expect(html).toContain('Por console');
    expect(html).not.toContain('Adicionar jogo');
    expect(html).toContain('href="/library/game/RO1-mario01"');
    expect(html).toContain('aria-current="page"');
    expect(html).toContain('Super Mario 64');
    expect(html).toContain('A Link to the Past');
    // Alphabetical default: A Link to the Past renders before Super Mario 64 and Minish Cap
    expect(html.indexOf('A Link to the Past')).toBeLessThan(html.indexOf('Super Mario 64'));
    expect(html.indexOf('Super Mario 64')).toBeLessThan(html.indexOf('The Legend of Zelda: The Minish Cap'));
  });

  it('filters, sorts alphabetically, and groups by console alphabetically', () => {
    const games = [
      sampleGame('RO1-zelda01', 'Zelda', 'Game Boy Advance'),
      sampleGame('RO1-metroid', 'Metroid Fusion', 'Game Boy Advance'),
      sampleGame('RO1-chrono', 'Chrono Trigger', 'Super Nintendo Entertainment System'),
    ];

    expect(sortLibraryAlphabetical(games).map((g) => g.title)).toEqual([
      'Chrono Trigger',
      'Metroid Fusion',
      'Zelda',
    ]);

    const grouped = groupLibraryByConsole(games);
    expect(grouped.map((g) => g.consoleName)).toEqual([
      'Game Boy Advance',
      'Super Nintendo Entertainment System',
    ]);
    expect(grouped[0].games.map((g) => g.title)).toEqual(['Metroid Fusion', 'Zelda']);

    expect(filterLibraryGames(games, 'metroid', '').map((g) => g.code)).toEqual(['RO1-metroid']);
    expect(filterLibraryGames(games, '', 'Super Nintendo Entertainment System').map((g) => g.code)).toEqual([
      'RO1-chrono',
    ]);
  });
});
