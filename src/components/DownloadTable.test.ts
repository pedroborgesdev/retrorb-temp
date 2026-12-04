import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { DownloadTable, type DownloadRow } from './DownloadTable';
import type { CatalogItem } from '../types/contracts';

describe('DownloadTable', () => {
  it('organiza os arquivos em abas por provedor sem repetir provedor e formato na tabela', () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    const item: CatalogItem = {
      source: 'romsfun',
      title: 'Pokémon Sapphire Version',
      url: 'https://romsfun.com/roms/gba/sapphire.html',
      icon: null,
      console: 'Game Boy Advance',
      size: '16 MB',
      downloads: 1000,
    };

    const files: DownloadRow[] = [
      {
        filename: 'Pokemon Sapphire (USA).zip',
        type: 'ZIP',
        code: 'ABCD-1234',
        size: '16 MB',
        download_url: 'https://cdn.romsfun.com/sapphire.zip',
        provider: 'romsfun',
        provider_label: 'RomsFun',
      },
      {
        filename: 'Pokemon Saphire (Europe).7z',
        type: '7Z',
        size: '14 MB',
        download_url: 'https://cdn.romspure.cc/sapphire.7z',
        provider: 'romspure',
        provider_label: 'RomsPure',
        gameUrl: 'https://romspure.cc/roms/gba/sapphire/',
        fileIndex: 0,
      },
    ];

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(
          MemoryRouter,
          null,
          createElement(DownloadTable, {
            files,
            item,
            live: true,
            providers: [
              { provider: 'romsfun', label: 'RomsFun', state: 'success', fileCount: 1 },
              { provider: 'romspure', label: 'RomsPure', state: 'success', fileCount: 1 },
              { provider: 'vimm', label: "Vimm's Lair", state: 'loading', fileCount: 0 },
            ],
            onClose: () => undefined,
          }),
        ),
      ),
    );

    expect(html).toContain('role="tablist"');
    expect(html).toContain('role="tab"');
    expect(html).toContain('RomsFun');
    expect(html).toContain('RomsPure');
    expect(html).toContain('Vimm&#x27;s Lair');
    expect(html.match(/role="tab"/g)).toHaveLength(3);
    expect(html).not.toContain('Verificando links');
    expect(html).toContain('Pokemon Sapphire (USA).zip');
    expect(html).toContain('>Formato<');
    expect(html).toContain('>ZIP<');
    expect(html).not.toContain('>Provedor<');
    expect(html).toContain('aria-label="Copiar código da ROM Pokemon Sapphire (USA).zip"');
    expect(html).not.toContain('>Código<');
    expect(html).toContain('truncate text-right font-mono');
  });
});
