import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { AppShell } from './AppShell';

function renderShell(initialEntry: string): string {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client },
      createElement(
        MemoryRouter,
        { initialEntries: [initialEntry] },
        createElement(
          Routes,
          null,
          createElement(
            Route,
            { element: createElement(AppShell) },
            createElement(Route, { path: '*', element: null }),
          ),
        ),
      ),
    ),
  );
}

describe('AppShell Header search', () => {
  it('exibe atalho Ctrl K quando o campo está vazio e botões Limpar/Buscar quando há texto', () => {
    const emptyHtml = renderShell('/');
    expect(emptyHtml).toContain('aria-label="Pesquisar jogos"');
    expect(emptyHtml).toContain('Ctrl K');
    expect(emptyHtml).not.toContain('aria-label="Buscar"');
    expect(emptyHtml).not.toContain('aria-label="Limpar pesquisa"');

    const filledHtml = renderShell('/explore?q=zelda+minish+cap');
    expect(filledHtml).toContain('value="zelda minish cap"');
    expect(filledHtml).toContain('aria-label="Limpar pesquisa"');
    expect(filledHtml).toContain('type="submit" aria-label="Buscar"');
  });
});
