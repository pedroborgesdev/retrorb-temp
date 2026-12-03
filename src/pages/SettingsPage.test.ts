import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import type { ProvidersResponse } from '../types/contracts';
import { SettingsPage } from './SettingsPage';

describe('SettingsPage CAPTCHA settings', () => {
  it('explica a dependência e oferece configuração local da chave', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData<ProvidersResponse>(PROVIDERS_QUERY_KEY, { providers: [] });

    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(
          MemoryRouter,
          { initialEntries: ['/settings?tab=captchas'] },
          createElement(SettingsPage),
        ),
      ),
    );

    expect(html).toContain('Chave da API 2Captcha');
    expect(html).toContain('Algumas fontes protegem páginas com Cloudflare Turnstile');
    expect(html).toContain('Sem ela, essas fontes aparecem como inoperantes');
    expect(html).toContain('aria-label="Chave da API 2Captcha"');
  });
});
