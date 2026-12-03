import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { Artwork } from './ui';

describe('Artwork', () => {
  it('renders transparent artwork without bg-hover or rectangular clipping and applies imgClassName', () => {
    const html = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-box-3d.png',
        title: 'Game 3D Box',
        transparent: true,
        fit: 'contain',
        imgClassName: 'drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]',
      }),
    );

    expect(html).toContain('bg-transparent');
    expect(html).not.toContain('bg-hover');
    expect(html).not.toContain('overflow-hidden');
    expect(html).toContain('drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]');
  });

  it('retains bg-hover and overflow-hidden by default', () => {
    const html = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-cover.jpg',
        title: 'Default Cover',
      }),
    );

    expect(html).toContain('bg-hover');
    expect(html).toContain('overflow-hidden');
    expect(html).not.toContain('bg-transparent');
  });

  it('uses resolvedSrc data URI directly without hitting /api/image', () => {
    const html = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-cover.jpg',
        resolvedSrc: 'data:image/jpeg;base64,AQID',
        title: 'Bundled Cover',
      }),
    );

    expect(html).toContain('src="data:image/jpeg;base64,AQID"');
    expect(html).not.toContain('/api/image');
  });

  it('renders nothing inside container when deferLoad is true and resolvedSrc is absent', () => {
    const html = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-cover.jpg',
        deferLoad: true,
        title: 'Deferred Cover',
      }),
    );

    expect(html).not.toContain('<img');
    expect(html).not.toContain('Imagem indisponível');
  });
});
