import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { ScreenshotGallery } from './ScreenshotGallery';

describe('ScreenshotGallery', () => {
  it('renders screenshots in a single horizontal row with left/right arrow controls', () => {
    const html = renderToStaticMarkup(
      createElement(ScreenshotGallery, {
        images: [
          'https://example.com/screen1.jpg',
          'https://example.com/screen2.jpg',
          'https://example.com/screen3.jpg',
          'https://example.com/screen4.jpg',
        ],
      }),
    );

    expect(html).toContain('flex-nowrap');
    expect(html).toContain('overflow-x-auto');
    expect(html).not.toContain('grid-cols-2');
    expect(html).not.toContain('grid-cols-3');
    expect(html).toContain('Capturas anteriores');
    expect(html).toContain('Próximas capturas');
  });
});
