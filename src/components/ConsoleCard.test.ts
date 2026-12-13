import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { ConsoleCard } from './ConsoleCard';
import type { ConsoleEntry } from '../types/contracts';

function makeConsole(image: string | null): ConsoleEntry {
  return {
    name: 'Nintendo GameCube',
    image,
    correlative_names: ['Nintendo GameCube', 'GameCube'],
    providers: [],
  };
}

describe('ConsoleCard', () => {
  it('routes remote console logos through /api/image cache proxy with width 360', () => {
    const remoteUrl = 'https://raw.githubusercontent.com/PRO100BYTE/console-logos/main/Nintendo%20GameCube.png';
    const html = renderToStaticMarkup(
      createElement(
        MemoryRouter,
        null,
        createElement(ConsoleCard, {
          console: makeConsole(remoteUrl),
        }),
      ),
    );

    expect(html).toContain('/api/image?url=');
    expect(html).toContain('w=360');
    expect(html).not.toContain(`src="${remoteUrl}"`);
  });

  it('uses resolvedImage data URI directly when preloaded from the batch cache', () => {
    const remoteUrl = 'https://raw.githubusercontent.com/PRO100BYTE/console-logos/main/Nintendo%20GameCube.png';
    const html = renderToStaticMarkup(
      createElement(
        MemoryRouter,
        null,
        createElement(ConsoleCard, {
          console: makeConsole(remoteUrl),
          resolvedImage: 'data:image/png;base64,iVBORw0KGgo=',
        }),
      ),
    );

    expect(html).toContain('src="data:image/png;base64,iVBORw0KGgo="');
    expect(html).not.toContain('/api/image');
  });

  it('renders fallback gamepad icon when console image is missing', () => {
    const html = renderToStaticMarkup(
      createElement(
        MemoryRouter,
        null,
        createElement(ConsoleCard, {
          console: makeConsole(null),
        }),
      ),
    );

    expect(html).not.toContain('<img');
    expect(html).toContain('Nintendo GameCube — image unavailable');
  });

  it('uses neutral lighter gray highlights without colored accent styling', () => {
    const html = renderToStaticMarkup(
      createElement(
        MemoryRouter,
        null,
        createElement(ConsoleCard, {
          console: makeConsole(null),
          accent: 'coral',
        }),
      ),
    );

    expect(html).toContain('bg-muted/40');
    expect(html).toContain('hover:border-muted/60');
    expect(html).not.toContain('bg-brand-');
    expect(html).not.toContain('border-brand-');
    expect(html).not.toContain('retro-lume-wash');
    expect(html).not.toContain('text-accent');
  });
});
