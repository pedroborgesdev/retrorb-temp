import { beforeEach, describe, expect, it } from 'vitest';
import { hydrateLibraryState, useLibrary } from './useLibrary';
import type { ProviderDescriptor } from '../types/contracts';

const initialSnapshot = useLibrary.getState();

describe('useLibrary non-destructive hydration and provider reconciliation', () => {
  beforeEach(() => {
    useLibrary.setState({
      entries: [],
      recents: [],
      handoffs: [],
      notice: null,
      sourceErrors: {},
      preferences: {
        ...initialSnapshot.preferences,
        enabledSources: ['romsfun', 'romspure', 'romsgames', 'wowroms', 'vimm'],
        knownSources: undefined,
      },
    });
  });

  it('preserva biblioteca, histórico e preferências de fontes dinâmicas desconhecidas no build', () => {
    const saved = {
      entries: [
        {
          id: 'example_roms:https://example.com/game/1',
          source: 'example_roms',
          title: 'Chrono Trigger',
          url: 'https://example.com/game/1',
          icon: null,
          console: 'Super Nintendo Entertainment System',
          size: '4 MB',
          downloads: 42,
          addedAt: '2026-11-29T00:00:00.000Z',
          favorite: true,
          inLibrary: true,
        },
        {
          id: 'bad:1',
          source: 'INVALID!',
          title: 'Corrupted',
          url: null,
          icon: null,
          console: null,
          size: null,
          downloads: null,
          addedAt: '2026-11-29T00:00:00.000Z',
          favorite: false,
          inLibrary: true,
        },
      ],
      recents: ['chrono trigger'],
      handoffs: [
        {
          id: 'h1',
          title: 'Chrono Trigger',
          source: 'example_roms',
          filename: 'chrono.zip',
          size: '4 MB',
          icon: null,
          date: '2026-11-29T00:00:00.000Z',
          gameUrl: 'https://example.com/game/1',
        },
      ],
      preferences: {
        theme: 'dark',
        accent: 'brand',
        cardSize: 'comfortable',
        density: 'comfortable',
        enabledSources: ['romsfun', 'example_roms', 'INVALID!'],
        knownSources: ['romsfun', 'romspure', 'example_roms'],
        view: 'grid',
        hfApiKey: '',
        hfModel: 'openai/gpt-oss-120b',
      },
    };

    const hydrated = hydrateLibraryState(saved, useLibrary.getState());
    expect(hydrated.entries).toHaveLength(1);
    expect(hydrated.entries[0].source).toBe('example_roms');
    expect(hydrated.handoffs).toHaveLength(1);
    expect(hydrated.handoffs[0].source).toBe('example_roms');
    expect(hydrated.recents).toEqual(['chrono trigger']);
    // Fonte dinâmica válida é preservada; apenas a sintaticamente inválida é descartada.
    expect(hydrated.preferences.enabledSources).toEqual(['romsfun', 'example_roms']);
    expect(hydrated.preferences.knownSources).toEqual(['romsfun', 'romspure', 'example_roms']);
  });

  it('reconcilia novos provedores descobertos sem apagar fontes temporariamente ausentes ou reabilitar desativadas', () => {
    useLibrary.setState((s) => ({
      preferences: {
        ...s.preferences,
        enabledSources: ['romsfun', 'removed_yaml'],
        knownSources: ['romsfun', 'romspure', 'removed_yaml'],
      },
    }));

    const discovered: ProviderDescriptor[] = [
      { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
      { id: 'romspure', label: 'RomsPure', domain: 'romspure.cc', palette: 'orange', texture: 'grid', enabled_by_default: true },
      { id: 'new_yaml', label: 'New YAML', domain: 'new.example', palette: 'green', texture: 'dots', enabled_by_default: true },
      { id: 'opt_in_yaml', label: 'Opt In', domain: 'opt.example', palette: 'teal', texture: 'grid', enabled_by_default: false },
    ];

    useLibrary.getState().reconcileProviders(discovered);

    const prefs = useLibrary.getState().preferences;
    expect(prefs.enabledSources).toEqual(['romsfun', 'removed_yaml', 'new_yaml']);
    expect(prefs.enabledSources).not.toContain('romspure');
    expect(prefs.enabledSources).not.toContain('opt_in_yaml');
    expect(prefs.knownSources).toEqual(['romsfun', 'romspure', 'new_yaml', 'opt_in_yaml', 'removed_yaml']);
  });

  it('persiste e hidrata a preferência exploreGrouping (grouped | by_provider)', () => {
    const saved = {
      preferences: {
        exploreGrouping: 'grouped',
      },
    };
    const hydrated = hydrateLibraryState(saved, useLibrary.getState());
    expect(hydrated.preferences.exploreGrouping).toBe('grouped');

    const byProvider = hydrateLibraryState({ preferences: { exploreGrouping: 'by_provider' } }, useLibrary.getState());
    expect(byProvider.preferences.exploreGrouping).toBe('by_provider');

    const legacy = hydrateLibraryState({ preferences: {} }, useLibrary.getState());
    expect(legacy.preferences.exploreGrouping).toBe('grouped');

    const fallback = hydrateLibraryState({ preferences: { exploreGrouping: 'unknown_mode' } }, useLibrary.getState());
    expect(fallback.preferences.exploreGrouping).toBe('grouped');
  });

  it('persiste a chave do resolvedor local e usa vazio para perfis antigos', () => {
    const configured = hydrateLibraryState({ preferences: { captchaApiKey: 'captcha-key' } }, useLibrary.getState());
    expect(configured.preferences.captchaApiKey).toBe('captcha-key');

    const legacy = hydrateLibraryState({ preferences: {} }, useLibrary.getState());
    expect(legacy.preferences.captchaApiKey).toBe('');
  });

  it('usa animationsEnabled true como padrão e preserva quando desativado', () => {
    const legacy = hydrateLibraryState({ preferences: {} }, useLibrary.getState());
    expect(legacy.preferences.animationsEnabled).toBe(true);

    const disabled = hydrateLibraryState({ preferences: { animationsEnabled: false } }, useLibrary.getState());
    expect(disabled.preferences.animationsEnabled).toBe(false);
  });

  it('descarta ajustes de interface removidos e preserva as demais preferências antigas', () => {
    const hydrated = hydrateLibraryState({ preferences: {
      accent: 'blue', cardSize: 'compact', density: 'compact', uiScale: 1.5,
      theme: 'light', language: 'pt-BR', animationsEnabled: false,
      resourceSetupComplete: true, enabledSources: ['romsfun'], aiProvider: 'api',
    } }, useLibrary.getState());
    for (const key of ['accent', 'cardSize', 'density', 'uiScale']) {
      expect(hydrated.preferences).not.toHaveProperty(key);
    }
    expect(hydrated.preferences).toMatchObject({
      theme: 'light', language: 'pt-BR', animationsEnabled: false,
      resourceSetupComplete: true, enabledSources: ['romsfun'], aiProvider: 'api',
    });
  });

  it('usa en como idioma padrão, persiste idiomas suportados e traduz avisos da biblioteca', () => {
    const legacy = hydrateLibraryState({ preferences: {} }, useLibrary.getState());
    expect(legacy.preferences.language).toBe('en');

    const english = hydrateLibraryState({ preferences: { language: 'en' } }, useLibrary.getState());
    expect(english.preferences.language).toBe('en');

    const german = hydrateLibraryState({ preferences: { language: 'de' } }, useLibrary.getState());
    expect(german.preferences.language).toBe('de');

    const fallback = hydrateLibraryState({ preferences: { language: 'fr' } }, useLibrary.getState());
    expect(fallback.preferences.language).toBe('en');

    const sample = {
      source: 'romsfun' as const,
      title: 'Chrono Trigger',
      url: 'https://romsfun.com/game/chrono',
      icon: null,
      console: 'SNES',
      size: '4 MB',
      downloads: 10,
    };
    useLibrary.getState().setPreferences({ language: 'en' });
    useLibrary.getState().save(sample);
    expect(useLibrary.getState().notice).toBe('Game saved to library.');
    useLibrary.getState().remove('romsfun:https://romsfun.com/game/chrono');
    expect(useLibrary.getState().notice).toBe('Game removed from library.');

    useLibrary.getState().setPreferences({ language: 'pt-BR' });
    useLibrary.getState().save(sample);
    expect(useLibrary.getState().notice).toBe('Jogo salvo na biblioteca.');
  });
});
