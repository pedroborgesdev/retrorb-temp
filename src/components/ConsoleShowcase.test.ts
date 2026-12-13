import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { ConsoleShowcase, matchesConsoleBrand } from './ConsoleShowcase';
import type { ConsoleEntry } from '../types/contracts';

function makeConsole(name: string, image: string | null = null): ConsoleEntry {
  return {
    name,
    image,
    correlative_names: [name],
    providers: [
      {
        name: 'romsgames',
        console_name: name,
        consult: {
          method: 'GET' as const,
          url: 'https://example.com',
          params: {},
          pagination: { mode: 'query' as const, page_param: 'page' },
        },
      },
    ],
  };
}

function renderShowcase(consoles: ConsoleEntry[], isPending = false, animationsEnabled = true): string {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return renderToStaticMarkup(
    createElement(
      QueryClientProvider,
      { client },
      createElement(
        MemoryRouter,
        null,
        createElement(ConsoleShowcase, { consoles, isPending, animationsEnabled }),
      ),
    ),
  );
}

describe('matchesConsoleBrand', () => {
  it('identifies PlayStation, Nintendo, Sega, Xbox and Atari platforms', () => {
    expect(matchesConsoleBrand({ name: 'PlayStation 2', correlative_names: ['PS2'] }, 'playstation')).toBe(true);
    expect(matchesConsoleBrand({ name: 'Nintendo GameCube', correlative_names: ['GameCube'] }, 'nintendo')).toBe(true);
    expect(matchesConsoleBrand({ name: 'Sega Dreamcast', correlative_names: ['Dreamcast'] }, 'sega')).toBe(true);
    expect(matchesConsoleBrand({ name: 'Xbox 360', correlative_names: [] }, 'xbox')).toBe(true);
    expect(matchesConsoleBrand({ name: 'Atari 2600', correlative_names: [] }, 'atari')).toBe(true);
    expect(matchesConsoleBrand({ name: 'Neo Geo AES', correlative_names: [] }, 'playstation')).toBe(false);
  });
});

describe('ConsoleShowcase', () => {
  it('renders native-theme header, brand filters, proxied logos, fallback icon and /consoles link', () => {
    const remoteLogo = 'https://raw.githubusercontent.com/PRO100BYTE/console-logos/main/PlayStation%202.png';
    const html = renderShowcase([
      makeConsole('PlayStation 2', remoteLogo),
      makeConsole('Nintendo 64', null),
      makeConsole('Sega Dreamcast', remoteLogo),
    ]);

    expect(html).toContain('Explore by console');
    expect(html).toContain('href="/consoles"');
    expect(html).toContain('View all');
    expect(html).toContain('Featured');
    expect(html).toContain('PlayStation');
    expect(html).toContain('Nintendo');
    expect(html).toContain('Sega');
    expect(html).not.toContain('Xbox');
    expect(html).toContain('/explore?console=PlayStation+2');
    expect(html).toContain('/explore?console=Nintendo+64');
    expect(html).toContain('/api/image?url=');
    expect(html).toContain('w=360');
    expect(html).toContain('Nintendo 64 — image unavailable');
    expect(html).toContain('data-console-shelf');
    expect(html).not.toContain('retro-stage-glow');
    expect(html).not.toContain('retro-stage-grid');
  });

  it('omits retro-rise entry animation classes when animationsEnabled is false', () => {
    const html = renderShowcase([makeConsole('PlayStation 2')], false, false);
    expect(html).not.toContain('retro-rise');
  });

  it('renders loading state while pending and fallback link when empty', () => {
    const loadingHtml = renderShowcase([], true);
    expect(loadingHtml).toContain('Loading platforms');

    const emptyHtml = renderShowcase([], false);
    expect(emptyHtml).toContain('Browse games by console');
    expect(emptyHtml).toContain('href="/consoles"');
  });
});
