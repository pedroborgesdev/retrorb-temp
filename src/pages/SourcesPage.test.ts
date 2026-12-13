import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import { useLibrary } from '../store/useLibrary';
import type { ProvidersResponse } from '../types/contracts';
import { SourcesPage } from './SourcesPage';

function renderSourcesPage(client: QueryClient): string {
  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client },
      createElement(
        MemoryRouter,
        { initialEntries: ['/sources'] },
        createElement(SourcesPage),
      ),
    ),
  );
}

describe('SourcesPage', () => {
  it('renderiza estado vazio e área de importação YAML quando não há provedores cadastrados', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: [],
      import_dir: '/srv/retrorb/sources',
    });

    const html = renderSourcesPage(client);
    expect(html).toContain('Sources');
    expect(html).toContain('Import .yaml');
    expect(html).toContain('Reload folder');
    expect(html).toContain('/srv/retrorb/sources');
    expect(html).toContain('No imported sources');
    expect(html).toContain('Paste YAML manually');
  });

  it('lista fontes importadas com nome do arquivo YAML, domínio e controles de ativação/remoção', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: [
        { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
        { id: 'custom_roms', label: 'Custom ROMs', domain: 'custom.example', palette: 'blue', texture: 'grid', enabled_by_default: true },
      ],
      import_dir: '/home/user/.config/retrorb/plugins',
      source_files: {
        romsfun: 'romsfun.yaml',
        custom_roms: 'custom_roms.yaml',
      },
    });

    const html = renderSourcesPage(client);
    expect(html).toContain('Active sources (2)');
    expect(html).toContain('RomsFun');
    expect(html).toContain('romsfun.yaml');
    expect(html).toContain('romsfun.com');
    expect(html).toContain('Custom ROMs');
    expect(html).toContain('custom_roms.yaml');
    expect(html).toContain('/home/user/.config/retrorb/plugins');
    expect(html).toContain('aria-label="Enable RomsFun"');
    expect(html).toContain('aria-label="Remove Custom ROMs"');
  });

  it('marca uma fonte com CAPTCHA como inoperante enquanto a chave não estiver configurada', () => {
    useLibrary.setState((state) => ({
      preferences: {
        ...state.preferences,
        captchaApiKey: '',
        enabledSources: ['vimm'],
      },
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: [{
        id: 'vimm', label: "Vimm's Lair", domain: 'vimm.net', palette: 'blue', texture: 'grid', enabled_by_default: true,
        captcha: { required: true, solver: '2captcha', type: 'turnstile' },
      }],
      source_files: { vimm: 'vimm.yaml' },
    });

    const html = renderSourcesPage(client);
    expect(html).toContain('Inoperable: configure the CAPTCHA solver key');
    expect(html).toContain('Configure CAPTCHA');
    expect(html).toContain('aria-checked="false"');
    expect(html).toContain('disabled=""');
  });

  it('renderiza textos traduzidos nos idiomas pt-BR, es e de', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: [],
      import_dir: '/home/user/.config/retrorb/plugins',
    });

    const cases = [
      { lang: 'pt-BR' as const, title: 'Fontes', empty: 'Nenhuma fonte importada', reload: 'Recarregar pasta' },
      { lang: 'es' as const, title: 'Fuentes', empty: 'No hay fuentes importadas', reload: 'Recargar carpeta' },
      { lang: 'de' as const, title: 'Quellen', empty: 'Keine importierten Quellen', reload: 'Ordner neu laden' },
    ];

    const previous = useLibrary.getState().preferences.language;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialLanguage = initialPreferences.language;

    try {
      for (const c of cases) {
        useLibrary.getState().setPreferences({ language: c.lang });
        initialPreferences.language = c.lang;
        const html = renderSourcesPage(client);
        expect(html).toContain(c.title);
        expect(html).toContain(c.empty);
        expect(html).toContain(c.reload);
      }
    } finally {
      initialPreferences.language = initialLanguage;
      useLibrary.getState().setPreferences({ language: previous });
    }
  });
});
