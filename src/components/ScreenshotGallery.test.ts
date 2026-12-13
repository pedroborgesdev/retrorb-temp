import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { ScreenshotGallery } from './ScreenshotGallery';
import { useLibrary } from '../store/useLibrary';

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
    expect(html).toContain('Previous screenshots');
    expect(html).toContain('Next screenshots');
  });

  it('localizes gallery heading and aria labels', () => {
    const previous = useLibrary.getState().preferences.language;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialLanguage = initialPreferences.language;
    useLibrary.getState().setPreferences({ language: 'en' });
    initialPreferences.language = 'en';
    try {
      const html = renderToStaticMarkup(
        createElement(ScreenshotGallery, {
          images: ['https://example.com/screen1.jpg', 'https://example.com/screen2.jpg'],
        }),
      );
      expect(html).toContain('Screenshots');
      expect(html).toContain('2 images');
      expect(html).toContain('Previous screenshots');
      expect(html).toContain('Next screenshots');
    } finally {
      initialPreferences.language = initialLanguage;
      useLibrary.getState().setPreferences({ language: previous });
    }
  });
});
