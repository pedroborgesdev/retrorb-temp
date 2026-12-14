import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement, type ComponentType } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppShell } from './AppShell';
import { AppUpdateModal, hasPendingUpdate, shouldPromptUpdate } from './AppUpdateModal';
import type { AppUpdateState } from '../api/desktop';

function renderShell(initialEntry: string, ShellComponent: ComponentType = AppShell): string {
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
            { element: createElement(ShellComponent) },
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
    expect(emptyHtml).toContain('aria-label="Search games"');
    expect(emptyHtml).toContain('Ctrl K');
    expect(emptyHtml).not.toContain('aria-label="Search"');
    expect(emptyHtml).not.toContain('aria-label="Clear search"');
    expect(emptyHtml).not.toContain('Favoritos');
    expect(emptyHtml).not.toContain('/favorites');

    const filledHtml = renderShell('/explore?q=zelda+minish+cap');
    expect(filledHtml).toContain('value="zelda minish cap"');
    expect(filledHtml).toContain('aria-label="Clear search"');
    expect(filledHtml).toContain('type="submit" aria-label="Search"');
    expect(filledHtml).toContain('href="/retroarch"');
    expect(filledHtml).toContain('RetroArch');
    expect(filledHtml).toContain('href="/downloads"');
    expect(filledHtml).toContain('aria-label="Updates"');
    expect(filledHtml).toContain('aria-label="Logs"');
    expect(filledHtml.indexOf('href="/downloads"')).toBeLessThan(filledHtml.indexOf('aria-label="Updates"'));
    expect(filledHtml.indexOf('aria-label="Updates"')).toBeLessThan(filledHtml.indexOf('aria-label="Logs"'));
    expect(emptyHtml).toContain('href="https://discord.gg/drfVX2UrDQ"');
    expect(emptyHtml).toContain('aria-label="Join the Retrorb Discord server"');
    expect(emptyHtml).toContain('Retrorb Discord');
    expect(emptyHtml).not.toContain(' title="');
  });
});

describe('AppShell LibrarySidebar slot', () => {
  it('renderiza o slot animado da sidebar nas rotas da biblioteca e do RetroArch', () => {
    const homeHtml = renderShell('/');
    expect(homeHtml).not.toContain('retro-library-sidebar-slot');
    expect(homeHtml).not.toContain('aria-label="Installed games in library"');

    const libraryHtml = renderShell('/library');
    expect(libraryHtml).toContain('retro-library-sidebar-slot');
    expect(libraryHtml).toContain('retro-library-sidebar-enter');
    expect(libraryHtml).toContain('aria-label="Installed games in library"');

    const installedGameHtml = renderShell('/library/game/RO1-abc');
    expect(installedGameHtml).toContain('retro-library-sidebar-slot');
    expect(installedGameHtml).toContain('retro-library-sidebar-enter');
    expect(installedGameHtml).toContain('aria-label="Installed games in library"');

    const retroArchHtml = renderShell('/retroarch');
    expect(retroArchHtml).toContain('retro-library-sidebar-slot');
    expect(retroArchHtml).toContain('retro-library-sidebar-enter');
    expect(retroArchHtml).toContain('aria-label="RetroArch sections"');
    expect(retroArchHtml).toContain('w-[224px] lg:w-[244px] xl:w-[264px] 2xl:w-[292px]');
    expect(retroArchHtml).toContain('Basic');
    expect(retroArchHtml).toContain('Advanced');
  });

  it('controla atributo data-animations e classes de animação via animationsEnabled', async () => {
    const enabledHtml = renderShell('/library');
    expect(enabledHtml).toContain('data-animations="on"');
    expect(enabledHtml).toContain('retro-library-sidebar-enter');
    expect(enabledHtml).toContain('retro-page-enter');

    vi.resetModules();
    const actual = await vi.importActual<typeof import('../store/useLibrary')>('../store/useLibrary');
    const disabledState = {
      ...actual.useLibrary.getState(),
      preferences: { ...actual.useLibrary.getState().preferences, animationsEnabled: false },
    };
    const mockUseLibrary = Object.assign(
      <T,>(selector?: (s: typeof disabledState) => T) => (selector ? selector(disabledState) : disabledState),
      actual.useLibrary,
      {
        getState: () => disabledState,
        getInitialState: () => disabledState,
      },
    );
    vi.doMock('../store/useLibrary', () => ({ ...actual, useLibrary: mockUseLibrary }));

    const { AppShell: DisabledAppShell } = await import('./AppShell');
    const disabledHtml = renderShell('/library', DisabledAppShell);
    expect(disabledHtml).toContain('data-animations="off"');
    expect(disabledHtml).not.toContain('retro-library-sidebar-enter');
    expect(disabledHtml).not.toContain('retro-page-enter');
  });
});

describe('AppUpdateModal and update prompt helpers', () => {
  const baseState: AppUpdateState = {
    status: 'available',
    currentVersion: '0.1.1',
    availableVersion: '0.1.2',
    releaseNotes: 'Correções gerais',
    releaseUrl: 'https://github.com/pedroborgesdev/retrorb-temp/releases/tag/v0.1.2',
    progressPercent: 0,
    transferredBytes: 0,
    totalBytes: 0,
    channel: 'stable',
    error: null,
    lastCheckedAt: '2026-12-14T00:00:00.000Z',
    canInstall: true,
    unsupportedReason: null,
  };

  it('identifica atualização pendente e controla exibição automática do popup por sessão', () => {
    expect(hasPendingUpdate(null)).toBe(false);
    expect(hasPendingUpdate({ ...baseState, status: 'not-available', availableVersion: null })).toBe(false);
    expect(hasPendingUpdate({ ...baseState, status: 'available' })).toBe(true);
    expect(hasPendingUpdate({ ...baseState, status: 'downloading', progressPercent: 45 })).toBe(true);
    expect(hasPendingUpdate({ ...baseState, status: 'downloaded', progressPercent: 100 })).toBe(true);

    expect(shouldPromptUpdate(baseState, null)).toBe(true);
    expect(shouldPromptUpdate(baseState, '0.1.2')).toBe(false);
    expect(shouldPromptUpdate({ ...baseState, availableVersion: '0.1.3' }, '0.1.2')).toBe(true);
    expect(shouldPromptUpdate({ ...baseState, status: 'downloading' }, null)).toBe(false);
  });

  it('renderiza popup no padrão Modal com botões de aceitar e negar quando há nova versão', () => {
    const html = renderToStaticMarkup(
      createElement(AppUpdateModal, {
        state: baseState,
        canCheck: true,
        installBlockReason: null,
        onAccept: () => {},
        onInstall: () => {},
        onCheck: () => {},
        onOpenRelease: () => {},
        onClose: () => {},
      }),
    );

    expect(html).toContain('retro-modal');
    expect(html).toContain('Update available');
    expect(html).toContain('Retrorb v0.1.2');
    expect(html).toContain('v0.1.1');
    expect(html).toContain('Update now');
    expect(html).toContain('Not now');
    expect(html).toContain('Correções gerais');
  });
});

afterEach(() => {
  vi.doUnmock('../store/useLibrary');
  vi.resetModules();
  vi.restoreAllMocks();
});
