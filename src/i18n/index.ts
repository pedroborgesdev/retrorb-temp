import { useCallback } from 'react';
import { useLibrary } from '../store/useLibrary';

export type Locale = 'en' | 'pt-BR' | 'es' | 'de';

export const SUPPORTED_LOCALES = ['en', 'pt-BR', 'es', 'de'] as const;

export const LOCALE_OPTIONS: ReadonlyArray<{
  value: Locale;
  label: string;
  nativeName: string;
  code: string;
}> = [
  { value: 'en', label: 'English', nativeName: 'English', code: 'EN' },
  { value: 'pt-BR', label: 'Português (Brasil)', nativeName: 'Português (Brasil)', code: 'PT-BR' },
  { value: 'es', label: 'Español', nativeName: 'Español', code: 'ES' },
  { value: 'de', label: 'Deutsch', nativeName: 'Deutsch', code: 'DE' },
];

export type LocaleDictionary<K extends string = string> = Record<Locale, Record<K, string>>;

export function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template;
  return template.replace(/\{\{(\w+)\}\}/g, (match, key: string) => {
    if (Object.prototype.hasOwnProperty.call(params, key) && params[key] !== undefined) {
      return String(params[key]);
    }
    return match;
  });
}

export function getLocale(): Locale {
  try {
    const lang = useLibrary.getState().preferences.language;
    if (SUPPORTED_LOCALES.includes(lang)) return lang;
  } catch {
    // Store not yet initialized
  }
  return 'en';
}

export function useLocale(): Locale {
  return useLibrary((s) => s.preferences.language);
}

export function syncDocumentLang(locale: Locale): void {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale;
  }
}

export function createTranslator<K extends string>(dict: LocaleDictionary<K>) {
  function t(key: K, params?: Record<string, string | number>, locale?: Locale): string {
    const resolvedLocale = locale ?? getLocale();
    const table = dict[resolvedLocale] ?? dict['en'];
    const template = table[key] ?? dict['en'][key] ?? key;
    return interpolate(template, params);
  }

  function useT(): (key: K, params?: Record<string, string | number>) => string {
    const locale = useLocale();
    return useCallback(
      (key: K, params?: Record<string, string | number>) => t(key, params, locale),
      [locale],
    );
  }

  return { useT, t };
}
