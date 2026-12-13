import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { useLibrary } from '../store/useLibrary';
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
        errorMessage: 'Timed out',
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

    expect(html).toContain('Provider status');
    expect(html).toContain('RomsFun');
    expect(html).toContain('Success · 2');
    expect(html).toContain('RomsPure');
    expect(html).toContain('Querying');
    expect(html).toContain('Vimm&#x27;s Lair');
    expect(html).toContain('Fetch failed');
    expect(html).toContain('aria-label="Retry Vimm&#x27;s Lair"');
  });

  it('traduz rótulos de status e botão de tentar novamente em en, es e de', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const entries: ProviderStatusEntry[] = [
      { provider: 'romsfun', label: 'RomsFun', state: 'success', fileCount: 3 },
      { provider: 'romspure', label: 'RomsPure', state: 'loading', fileCount: 0 },
      { provider: 'vimm', label: "Vimm's Lair", state: 'error', fileCount: 0, onRetry: () => {} },
    ];

    const cases = [
      { lang: 'pt-BR' as const, header: 'Status dos provedores', ok: 'Sucesso · 3', loading: 'Consultando', err: 'Falha ao buscar' },
      { lang: 'es' as const, header: 'Estado de los proveedores', ok: 'Éxito · 3', loading: 'Consultando', err: 'Error al consultar' },
      { lang: 'de' as const, header: 'Anbieterstatus', ok: 'Erfolg · 3', loading: 'Wird abgefragt', err: 'Abruf fehlgeschlagen' },
    ];

    const previous = useLibrary.getState().preferences.language;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialLanguage = initialPreferences.language;

    try {
      for (const c of cases) {
        useLibrary.getState().setPreferences({ language: c.lang });
        initialPreferences.language = c.lang;
        const html = renderToStaticMarkup(
          createElement(
            QueryClientProvider,
            { client },
            createElement(ProviderStatusBar, { entries }),
          ),
        );
        expect(html).toContain(c.header);
        expect(html).toContain(c.ok);
        expect(html).toContain(c.loading);
        expect(html).toContain(c.err);
      }
    } finally {
      initialPreferences.language = initialLanguage;
      useLibrary.getState().setPreferences({ language: previous });
    }
  });
});
