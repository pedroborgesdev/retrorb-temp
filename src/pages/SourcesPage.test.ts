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
      import_dir: '/srv/retromancy/sources',
    });

    const html = renderSourcesPage(client);
    expect(html).toContain('Fontes');
    expect(html).toContain('Importar .yaml');
    expect(html).toContain('Recarregar pasta');
    expect(html).toContain('/srv/retromancy/sources');
    expect(html).toContain('Nenhuma fonte importada');
    expect(html).toContain('Colar YAML manualmente');
  });

  it('lista fontes importadas com nome do arquivo YAML, domínio e controles de ativação/remoção', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, {
      providers: [
        { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
        { id: 'custom_roms', label: 'Custom ROMs', domain: 'custom.example', palette: 'blue', texture: 'grid', enabled_by_default: true },
      ],
      import_dir: 'api/providers',
      source_files: {
        romsfun: 'romsfun.yaml',
        custom_roms: 'custom_roms.yaml',
      },
    });

    const html = renderSourcesPage(client);
    expect(html).toContain('Fontes ativas (2)');
    expect(html).toContain('RomsFun');
    expect(html).toContain('romsfun.yaml');
    expect(html).toContain('romsfun.com');
    expect(html).toContain('Custom ROMs');
    expect(html).toContain('custom_roms.yaml');
    expect(html).toContain('api/providers');
    expect(html).toContain('aria-label="Habilitar RomsFun"');
    expect(html).toContain('aria-label="Remover Custom ROMs"');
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
    expect(html).toContain('Inoperante: configure a chave do resolvedor de CAPTCHA');
    expect(html).toContain('Configurar CAPTCHA');
    expect(html).toContain('aria-checked="false"');
    expect(html).toContain('disabled=""');
  });
});
