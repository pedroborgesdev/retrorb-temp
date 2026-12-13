import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import type { CoreSummary } from '../api/emulation';
import { SUPPORTED_LOCALES } from '../i18n';
import { emulationDict, t as emulationT } from '../i18n/emulation';
import { useLibrary } from '../store/useLibrary';
import { filterCoresCatalog, formatShortDate, formatStorageBytes, RetroArchPage } from './RetroArchPage';

const SAMPLE_CORES: CoreSummary[] = [
  {
    id: 'mgba',
    display_name: 'mGBA',
    description: 'Core GBA/GB/GBC',
    platforms: ['Game Boy Advance', 'Game Boy Color'],
    latest_version: '2026-12-01',
    installed: true,
    update_available: false,
    installed_count: 2,
    linked_games: 3,
    disk_usage_bytes: 5_242_880,
    requires_firmware: false,
    firmware_missing: false,
    os_supported: true,
  },
  {
    id: 'melondsds',
    display_name: 'melonDS DS',
    description: 'Nintendo DS core',
    platforms: ['Nintendo DS'],
    latest_version: '2026-12-01',
    installed: false,
    update_available: false,
    installed_count: 0,
    linked_games: 0,
    disk_usage_bytes: 0,
    requires_firmware: false,
    firmware_missing: false,
    os_supported: true,
  },
];

function renderPage(initialEntry: string): string {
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
        createElement(RetroArchPage),
      ),
    ),
  );
}

describe('RetroArchPage', () => {
  it('renderiza visão básica limpa por padrão sem depender de navegador', () => {
    const html = renderPage('/retroarch');
    expect(html).toContain('RetroArch');
    expect(html).toContain('Simple overview of your emulators');
    expect(html).toContain('Automatic setup');
    expect(html).toContain('Your emulators');
    expect(html).toContain('Advanced options');
    expect(html).not.toContain('Manage versions');
  });

  it('abre as seções de BIOS e avançadas diretamente via query string', () => {
    const fwHtml = renderPage('/retroarch?tab=firmware');
    expect(fwHtml).toContain('Import BIOS / Firmware');
    expect(fwHtml).toContain('All set!');

    const coresHtml = renderPage('/retroarch?tab=cores');
    expect(coresHtml).toContain('Emulators (Cores)');
    expect(coresHtml).toContain('Check for updates');

    const runtimeHtml = renderPage('/retroarch?tab=runtime');
    expect(runtimeHtml).toContain('RetroArch Runtime');

    const storageHtml = renderPage('/retroarch?tab=storage');
    expect(storageHtml).toContain('Emulation storage');
    expect(storageHtml).toContain('RetroArch runtimes');
  });

  it('filtra cores por texto, instalação e console e formata armazenamento', () => {
    expect(filterCoresCatalog(SAMPLE_CORES, '', 'installed', '').map((c) => c.id)).toEqual(['mgba']);
    expect(filterCoresCatalog(SAMPLE_CORES, '', 'available', '').map((c) => c.id)).toEqual(['melondsds']);
    expect(filterCoresCatalog(SAMPLE_CORES, 'nintendo ds', 'all', '').map((c) => c.id)).toEqual(['melondsds']);
    expect(filterCoresCatalog(SAMPLE_CORES, '', 'all', 'Game Boy Advance').map((c) => c.id)).toEqual(['mgba']);

    expect(formatStorageBytes(0)).toBe('0 B');
    expect(formatStorageBytes(1024 * 1024)).toContain('MB');
  });

  it('mantém paridade de chaves em todos os 4 idiomas e traduz via locale ativo', () => {
    const baseKeys = Object.keys(emulationDict['en']).sort();
    for (const locale of SUPPORTED_LOCALES) {
      expect(Object.keys(emulationDict[locale]).sort()).toEqual(baseKeys);
    }

    expect(emulationT('welcomeBanner.subtitle', undefined, 'pt-BR')).toBe('Obrigado por usar o Retrorb!');
    expect(emulationT('welcomeBanner.subtitle', undefined, 'en')).toBe('Thanks for using Retrorb!');
    expect(emulationT('welcomeBanner.subtitle', undefined, 'es')).toBe('¡Gracias por usar Retrorb!');
    expect(emulationT('welcomeBanner.subtitle', undefined, 'de')).toBe('Danke, dass du Retrorb nutzt!');

    const prev = useLibrary.getState().preferences.language;
    try {
      useLibrary.getState().setPreferences({ language: 'en' });
      expect(emulationT('subtitle.basic')).toBe('Simple overview of your emulators');
      expect(emulationT('basic.autoInstallTitle')).toBe('Automatic setup');
      expect(formatStorageBytes(1536)).toBe('1.5 KB');
      expect(formatShortDate('2026-05-15T12:00:00Z')).toContain('2026');

      useLibrary.getState().setPreferences({ language: 'es' });
      expect(emulationT('storage.title')).toBe('Almacenamiento de emulación');

      useLibrary.getState().setPreferences({ language: 'de' });
      expect(emulationT('cores.title')).toBe('Emulatoren (Cores)');
      expect(emulationT('page.checkUpdates')).toBe('Nach Updates suchen');
    } finally {
      useLibrary.getState().setPreferences({ language: prev });
    }
  });
});
