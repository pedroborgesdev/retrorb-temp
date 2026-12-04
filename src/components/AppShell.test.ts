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
    expect(emptyHtml).not.toContain('Favoritos');
    expect(emptyHtml).not.toContain('/favorites');

    const filledHtml = renderShell('/explore?q=zelda+minish+cap');
    expect(filledHtml).toContain('value="zelda minish cap"');
    expect(filledHtml).toContain('aria-label="Limpar pesquisa"');
    expect(filledHtml).toContain('type="submit" aria-label="Buscar"');
  });
});

describe('AppShell LibrarySidebar slot', () => {
  it('renderiza o slot animado da sidebar apenas nas rotas da biblioteca', () => {
    const homeHtml = renderShell('/');
    expect(homeHtml).not.toContain('retro-library-sidebar-slot');
    expect(homeHtml).not.toContain('aria-label="Jogos instalados na biblioteca"');

    const libraryHtml = renderShell('/library');
    expect(libraryHtml).toContain('retro-library-sidebar-slot');
    expect(libraryHtml).toContain('retro-library-sidebar-enter');
    expect(libraryHtml).toContain('aria-label="Jogos instalados na biblioteca"');

    const installedGameHtml = renderShell('/library/game/RO1-abc');
    expect(installedGameHtml).toContain('retro-library-sidebar-slot');
    expect(installedGameHtml).toContain('retro-library-sidebar-enter');
    expect(installedGameHtml).toContain('aria-label="Jogos instalados na biblioteca"');
  });
});
