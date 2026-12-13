import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { DownloadTable, type DownloadRow } from './DownloadTable';
import type { CatalogItem } from '../types/contracts';
import { useLibrary } from '../store/useLibrary';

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
    expect(html).toContain('>Format<');
    expect(html).toContain('>ZIP<');
    expect(html).not.toContain('>Provider<');
    expect(html).toContain('aria-label="Copy ROM code Pokemon Sapphire (USA).zip"');
    expect(html).not.toContain('>Code<');
    expect(html).toContain('truncate text-right font-mono');
  });

  it('explica o bloqueio Cloudflare somente no arquivo afetado', () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const item: CatalogItem = {
      source: 'romspure',
      title: 'Exemplo',
      url: 'https://romspure.cc/roms/example/',
      icon: null,
      console: 'Game Boy Advance',
      size: null,
      downloads: null,
    };
    const files: DownloadRow[] = [
      {
        filename: 'funciona.zip',
        type: 'ZIP',
        size: null,
        download_url: 'https://sto2.romsforever.co/funciona.zip',
        provider: 'romspure',
      },
      {
        filename: 'bloqueado.zip',
        type: 'ZIP',
        size: null,
        download_url: null,
        availability_reason: 'cloudflare_challenge',
        provider: 'romspure',
      },
    ];
    const html = renderToStaticMarkup(
      createElement(QueryClientProvider, { client },
        createElement(MemoryRouter, null,
          createElement(DownloadTable, { files, item, live: true, onClose: () => undefined }),
        ),
      ),
    );

    expect(html).toContain('funciona.zip');
    expect(html).toContain('bloqueado.zip');
    expect(html).toContain('The server for this file requires Cloudflare verification.');
    expect(html.match(/<p id="[^"]+-reason"[^>]*>The server for this file requires Cloudflare/g)).toHaveLength(1);
    expect(html).toContain('Unavailable');
    expect(html).toContain('>Download</button>');
  });

  it('mantém o download bloqueado se a resolução automática falhar', () => {
    const previous = useLibrary.getState().preferences.captchaApiKey;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialKey = initialPreferences.captchaApiKey;
    useLibrary.getState().setPreferences({ captchaApiKey: 'test-key' });
    initialPreferences.captchaApiKey = 'test-key';
    try {
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const item: CatalogItem = {
        source: 'romspure', title: 'Exemplo', url: 'https://romspure.cc/roms/example/',
        icon: null, console: null, size: null, downloads: null,
      };
      const files: DownloadRow[] = [
        { filename: 'bloqueado.zip', type: 'ZIP', size: null, download_url: null,
          availability_reason: 'cloudflare_challenge', can_resolve_challenge: true, provider: 'romspure' },
      ];
      const html = renderToStaticMarkup(
        createElement(QueryClientProvider, { client },
          createElement(MemoryRouter, null,
            createElement(DownloadTable, { files, item, live: true, onClose: () => undefined }),
          ),
        ),
      );
      expect(html).toContain('Verification did not unlock this file. Try another source for this game.');
      expect(html).toContain('>Unavailable</button>');
      expect(html).not.toContain('Resolve and download');
    } finally {
      initialPreferences.captchaApiKey = initialKey;
      useLibrary.getState().setPreferences({ captchaApiKey: previous });
    }
  });

  it('traduz cabeçalhos e botões conforme o idioma selecionado', () => {
    const previous = useLibrary.getState().preferences.language;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialLanguage = initialPreferences.language;
    useLibrary.getState().setPreferences({ language: 'de' });
    initialPreferences.language = 'de';
    try {
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const item: CatalogItem = {
        source: 'romsfun',
        title: 'Example',
        url: 'https://romsfun.com/roms/example.html',
        icon: null,
        console: 'Game Boy Advance',
        size: '16 MB',
        downloads: 10,
      };
      const files: DownloadRow[] = [
        {
          filename: 'example.zip',
          type: 'ZIP',
          size: '16 MB',
          download_url: 'https://cdn.romsfun.com/example.zip',
          provider: 'romsfun',
          provider_label: 'RomsFun',
        },
      ];
      const html = renderToStaticMarkup(
        createElement(
          QueryClientProvider,
          { client },
          createElement(
            MemoryRouter,
            null,
            createElement(DownloadTable, { files, item, live: true, onClose: () => undefined }),
          ),
        ),
      );
      expect(html).toContain('Verfügbare Dateien');
      expect(html).toContain('>Größe<');
      expect(html).toContain('Herunterladen</button>');
    } finally {
      initialPreferences.language = initialLanguage;
      useLibrary.getState().setPreferences({ language: previous });
    }
  });
});
