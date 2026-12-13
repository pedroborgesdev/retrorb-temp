import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import type { ProvidersResponse } from '../types/contracts';
import { SettingsPage } from './SettingsPage';

function renderSettings(initialEntry: string): string {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, { providers: [] });

  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client },
      createElement(
        MemoryRouter,
        { initialEntries: [initialEntry] },
        createElement(SettingsPage),
      ),
    ),
  );
}

afterEach(() => {
  vi.doUnmock('../store/useLibrary');
  vi.resetModules();
  vi.restoreAllMocks();
});

describe('SettingsPage CAPTCHA settings', () => {
  it('explica a dependência e oferece configuração local da chave', () => {
    const html = renderSettings('/settings?tab=captchas');

    expect(html).toContain('2Captcha API Key');
    expect(html).toContain('Some sources protect pages with Cloudflare Turnstile');
    expect(html).toContain('For optional downloads, verification attempts to unlock files automatically when loading game details.');
    expect(html).toContain('aria-label="2Captcha API Key"');
  });

  it('mantém o link antigo de Performance e mostra as animações em Geral', () => {
    const html = renderSettings('/settings?tab=performance');

    expect(html).toContain('General');
    expect(html).toContain('Interface animations');
    expect(html).toContain('aria-label="Enable interface animations"');
    expect(html).toContain('Enabled');
  });
});

describe('SettingsPage grouped categories', () => {
  it('reduz a navegação para cinco categorias e remove os quatro controles de interface', () => {
    const html = renderSettings('/settings');
    expect(html.match(/data-console-tab=/g)).toHaveLength(5);
    for (const label of ['General', 'Sources and downloads', 'Resources', 'AI', 'About and updates']) {
      expect(html).toContain(label);
    }
    for (const removed of ['Interface scale', 'Accent color', 'Card size', 'Density']) {
      expect(html).not.toContain(removed);
    }
    expect(html).toContain('Interface language');
    expect(html).toContain('aria-label="Theme"');
    expect(html).toContain('Interface animations');
  });

  it('reúne fontes, downloads e CAPTCHA mantendo os links antigos', () => {
    for (const tab of ['sources', 'downloads', 'captchas']) {
      const html = renderSettings(`/settings?tab=${tab}`);
      expect(html).toContain('2Captcha API Key');
      expect(html).toContain('href="/sources"');
      expect(html).toContain('Downloads');
    }
  });
});

describe('SettingsPage Language tab', () => {
  it('renderiza a aba Idioma via ?tab=language e ?tab=idioma com as 4 opções', () => {
    for (const url of ['/settings?tab=language', '/settings?tab=idioma']) {
      const html = renderSettings(url);
      expect(html).toContain('Interface language');
      expect(html).toContain('Português (Brasil)');
      expect(html).toContain('English');
      expect(html).toContain('Español');
      expect(html).toContain('Deutsch');
      expect(html).toContain('data-locale="en" aria-pressed="true"');
      expect(html).toContain('data-locale="pt-BR" aria-pressed="false"');
    }
  });

  it('remove a linha desabilitada de Idioma da aba Geral', () => {
    const html = renderSettings('/settings');
    expect(html).toContain('Launch on startup');
    expect(html).not.toContain('Interface disponível em português do Brasil.');
  });

  it('atualiza todos os textos ao trocar o idioma para pt-BR, es e de', async () => {
    const cases = [
      { locale: 'pt-BR' as const, title: 'Configurações', heading: 'Idioma da interface' },
      { locale: 'es' as const, title: 'Configuración', heading: 'Idioma de la interfaz' },
      { locale: 'de' as const, title: 'Einstellungen', heading: 'Sprache der Oberfläche' },
    ];

    for (const { locale, title, heading } of cases) {
      const actual = await vi.importActual<typeof import('../store/useLibrary')>('../store/useLibrary');
      const localeState = {
        ...actual.useLibrary.getState(),
        preferences: { ...actual.useLibrary.getState().preferences, language: locale },
      };
      const mockUseLibrary = Object.assign(
        <T,>(selector?: (s: typeof localeState) => T) => (selector ? selector(localeState) : localeState),
        actual.useLibrary,
        {
          getState: () => localeState,
          getInitialState: () => localeState,
        },
      );
      vi.resetModules();
      vi.doMock('../store/useLibrary', () => ({ ...actual, useLibrary: mockUseLibrary }));

      const { SettingsPage: LocalizedSettingsPage } = await import('./SettingsPage');
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, { providers: [] });
      const html = renderToStaticMarkup(
        createElement(
          QueryClientProvider,
          { client },
          createElement(
            MemoryRouter,
            { initialEntries: ['/settings?tab=language'] },
            createElement(LocalizedSettingsPage),
          ),
        ),
      );

      expect(html).toContain(title);
      expect(html).toContain(heading);
      expect(html).toContain(`data-locale="${locale}" aria-pressed="true"`);
    }
  });
});

describe('SettingsPage Updates tab', () => {
  it('renderiza a aba Atualizações via ?tab=updates e ?tab=atualizacoes', () => {
    for (const url of ['/settings?tab=updates', '/settings?tab=atualizacoes']) {
      const html = renderSettings(url);
      expect(html).toContain('Updates');
      expect(html).toContain('Current version');
      expect(html).toContain('Automatic updates are only available in the desktop app.');
    }
  });

  it('traduz a aba Atualizações para pt-BR, es e de', async () => {
    const cases = [
      { locale: 'pt-BR' as const, tab: 'Atualizações', desc: 'Atualizações automáticas estão disponíveis apenas no aplicativo desktop.' },
      { locale: 'es' as const, tab: 'Actualizaciones', desc: 'Las actualizaciones automáticas solo están disponibles en la aplicación de escritorio.' },
      { locale: 'de' as const, tab: 'Updates', desc: 'Automatische Updates sind nur in der Desktop-App verfügbar.' },
    ];

    for (const { locale, tab, desc } of cases) {
      const actual = await vi.importActual<typeof import('../store/useLibrary')>('../store/useLibrary');
      const localeState = {
        ...actual.useLibrary.getState(),
        preferences: { ...actual.useLibrary.getState().preferences, language: locale },
      };
      const mockUseLibrary = Object.assign(
        <T,>(selector?: (s: typeof localeState) => T) => (selector ? selector(localeState) : localeState),
        actual.useLibrary,
        {
          getState: () => localeState,
          getInitialState: () => localeState,
        },
      );
      vi.resetModules();
      vi.doMock('../store/useLibrary', () => ({ ...actual, useLibrary: mockUseLibrary }));

      const { SettingsPage: LocalizedSettingsPage } = await import('./SettingsPage');
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, { providers: [] });
      const html = renderToStaticMarkup(
        createElement(
          QueryClientProvider,
          { client },
          createElement(
            MemoryRouter,
            { initialEntries: ['/settings?tab=updates'] },
            createElement(LocalizedSettingsPage),
          ),
        ),
      );

      expect(html).toContain(tab);
      expect(html).toContain(desc);
    }
  });
});

describe('SettingsPage Resources tab', () => {
  it('renders the Resources category from its deep link', () => {
    const html = renderSettings('/settings?tab=resources');

    expect(html).toContain('Resources');
    expect(html).toContain('Resource management is only available in the desktop app.');
    expect(html).toContain('aria-pressed="true"');
  });
});
