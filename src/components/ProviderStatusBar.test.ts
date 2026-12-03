import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { ProviderStatusBar, type ProviderStatusEntry } from './ProviderStatusBar';

describe('ProviderStatusBar', () => {
  it('exibe os status Consultando, Sucesso e Falha ao buscar com ação de tentar novamente', () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    const entries: ProviderStatusEntry[] = [
      { provider: 'romsfun', label: 'RomsFun', state: 'success', fileCount: 2 },
      { provider: 'romspure', label: 'RomsPure', state: 'loading', fileCount: 0 },
      {
        provider: 'vimm',
        label: "Vimm's Lair",
        state: 'error',
        fileCount: 0,
        errorMessage: 'Tempo esgotado',
        onRetry: () => {},
      },
    ];

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(ProviderStatusBar, { entries }),
      ),
    );

    expect(html).toContain('Status dos provedores');
    expect(html).toContain('RomsFun');
    expect(html).toContain('Sucesso · 2');
    expect(html).toContain('RomsPure');
    expect(html).toContain('Consultando');
    expect(html).toContain('Vimm&#x27;s Lair');
    expect(html).toContain('Falha ao buscar');
    expect(html).toContain('aria-label="Tentar novamente em Vimm&#x27;s Lair"');
  });
});
