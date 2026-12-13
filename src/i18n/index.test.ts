import { afterEach, describe, expect, it } from 'vitest';
import {
  LOCALE_OPTIONS,
  SUPPORTED_LOCALES,
  createTranslator,
  getLocale,
  interpolate,
} from './index';
import { coreMessages, tCore } from './core';
import { useLibrary } from '../store/useLibrary';

describe('i18n core foundation', () => {
  afterEach(() => {
    useLibrary.getState().setPreferences({ language: 'en' });
  });

  it('exposes all 4 supported locales and options', () => {
    expect(SUPPORTED_LOCALES).toEqual(['en', 'pt-BR', 'es', 'de']);
    expect(LOCALE_OPTIONS.map((o) => o.value)).toEqual(['en', 'pt-BR', 'es', 'de']);
  });

  it('interpolates template placeholders cleanly', () => {
    expect(interpolate('Hello {{name}} ({{count}})', { name: 'Mario', count: 3 })).toBe('Hello Mario (3)');
    expect(interpolate('No params')).toBe('No params');
    expect(interpolate('Missing {{unknown}}', {})).toBe('Missing {{unknown}}');
  });

  it('reads current locale from useLibrary and translates via createTranslator', () => {
    const { t } = createTranslator({
      'pt-BR': { greet: 'Olá, {{who}}!' },
      en: { greet: 'Hello, {{who}}!' },
      es: { greet: '¡Hola, {{who}}!' },
      de: { greet: 'Hallo, {{who}}!' },
    });

    expect(getLocale()).toBe('en');
    expect(t('greet', { who: 'Link' })).toBe('Hello, Link!');

    useLibrary.getState().setPreferences({ language: 'pt-BR' });
    expect(getLocale()).toBe('pt-BR');
    expect(t('greet', { who: 'Link' })).toBe('Olá, Link!');

    useLibrary.getState().setPreferences({ language: 'de' });
    expect(getLocale()).toBe('de');
    expect(t('greet', { who: 'Link' })).toBe('Hallo, Link!');
    expect(t('greet', { who: 'Link' }, 'es')).toBe('¡Hola, Link!');
  });

  it('keeps identical key sets across all 4 locales in coreMessages', () => {
    const baseKeys = Object.keys(coreMessages['en']).sort();
    for (const locale of SUPPORTED_LOCALES) {
      const keys = Object.keys(coreMessages[locale]).sort();
      expect(keys).toEqual(baseKeys);
      for (const key of keys) {
        expect(coreMessages[locale][key as keyof (typeof coreMessages)['en']].trim().length).toBeGreaterThan(0);
      }
    }
    expect(tCore('settings.cat.language', undefined, 'pt-BR')).toBe('Idioma');
    expect(tCore('settings.cat.language', undefined, 'en')).toBe('Language');
    expect(tCore('settings.cat.language', undefined, 'es')).toBe('Idioma');
    expect(tCore('settings.cat.language', undefined, 'de')).toBe('Sprache');
  });
});
