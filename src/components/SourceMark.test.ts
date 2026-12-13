import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { PROVIDERS_QUERY_KEY } from '../hooks/useProviders';
import { SourceMark } from './SourceMark';

describe('SourceMark', () => {
  function renderMark(logo_url?: string) {
    const client = new QueryClient();
    client.setQueryData(PROVIDERS_QUERY_KEY, {
      providers: [{
        id: 'romsfun', label: 'Custom provider', domain: 'example.com',
        palette: 'blue', texture: 'dots', enabled_by_default: true, logo_url,
      }],
    });
    return renderToStaticMarkup(createElement(
      QueryClientProvider, { client }, createElement(SourceMark, { source: 'romsfun' }),
    ));
  }

  it('exibe a URL configurada nos metadados do provedor', () => {
    const html = renderMark('https://cdn.example.com/custom-logo.svg');
    expect(html).toContain('<img');
    expect(html).toContain('src="https://cdn.example.com/custom-logo.svg"');
  });

  it('exibe o nome quando não há URL, inclusive para IDs antes associados a logos fixas', () => {
    const html = renderMark();
    expect(html).not.toContain('<img');
    expect(html).toContain('Custom provider');
  });
});
