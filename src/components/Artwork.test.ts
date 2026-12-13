import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { Artwork, FadeImage } from './ui';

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

  it('supports crossfade and reveal transition modes cleanly during SSR', () => {
    const crossfadeHtml = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-box-3d.png',
        resolvedSrc: 'data:image/png;base64,AQID',
        title: '3D Box',
        transparent: true,
        fit: 'contain',
        transition: 'crossfade',
        imgClassName: 'drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]',
      }),
    );
    expect(crossfadeHtml).toContain('bg-transparent');
    expect(crossfadeHtml).toContain('src="data:image/png;base64,AQID"');
    expect(crossfadeHtml).toContain('drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]');

    const crossfadeDeferredHtml = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/example-box-3d.png',
        deferLoad: true,
        title: 'Deferred 3D Box',
        transition: 'crossfade',
      }),
    );
    expect(crossfadeDeferredHtml).not.toContain('<img');
    expect(crossfadeDeferredHtml).not.toContain('Imagem indisponível');

    const revealHtml = renderToStaticMarkup(
      createElement(Artwork, {
        src: 'https://images.launchbox-app.com/screenshot.jpg',
        resolvedSrc: 'data:image/jpeg;base64,AQID',
        title: 'Screenshot',
        transition: 'reveal',
      }),
    );
    expect(revealHtml).toContain('src="data:image/jpeg;base64,AQID"');
    expect(revealHtml).toContain('opacity:0');
    expect(revealHtml).toContain('transition:opacity 400ms ease-out');

    const fadeHtml = renderToStaticMarkup(
      createElement(FadeImage, {
        src: 'https://images.launchbox-app.com/banner.jpg',
        logicalKey: 'https://images.launchbox-app.com/banner.jpg',
        alt: 'Banner',
        targetOpacity: 0.3,
        imgClassName: 'size-full object-cover',
      }),
    );
    expect(fadeHtml).toContain('src="https://images.launchbox-app.com/banner.jpg"');
    expect(fadeHtml).toContain('opacity:0');
    expect(fadeHtml).toContain('size-full object-cover');
  });
});
