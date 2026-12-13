import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { InstalledGameView } from './InstalledGamePage';
import { useLibrary } from '../store/useLibrary';
import type { InstalledGameManifest } from '../types/contracts';

const SAMPLE_MANIFEST: InstalledGameManifest = {
  schema_version: 1,
  code: 'RO1-testfirered01',
  console: 'Game Boy Advance',
  source: 'romsfun',
  source_label: 'RomsFun',
  game_url: 'https://romsfun.com/roms/game-boy-advance/pokemon-firered.html',
  file_index: 0,
  title: 'Pokémon FireRed Version',
  installed_at: '2026-12-03T10:00:00Z',
  updated_at: '2026-12-03T10:00:00Z',
  install_dir: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01',
  primary_file: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01/Pokemon FireRed.zip',
  files: [
    {
      filename: 'Pokemon FireRed.zip',
      path: '/tmp/ROMS/Game Boy Advance/RO1-testfirered01/Pokemon FireRed.zip',
      size_bytes: 16_777_216,
      size_label: '16 MB',
      downloaded_at: '2026-12-03T10:00:00Z',
    },
  ],
  metadata: {
    name: 'Pokémon FireRed Version',
    description: 'Classic Kanto adventure.',
    developer: 'Game Freak',
    publisher: 'Nintendo',
    release_date: '2004-09-07',
    genres: ['Role-Playing'],
    stars_rate: 4.8,
    reviews_count: 1200,
    size: '16 MB',
  },
  images: {
    box_3d: {
      url: 'https://images.launchbox-app.com/firered-box-3d.png',
      cache_key: 'https://images.launchbox-app.com/firered-box-3d.png|w=720',
    },
    clear_logo: {
      url: 'https://images.launchbox-app.com/firered-logo.png',
      cache_key: 'https://images.launchbox-app.com/firered-logo.png|w=720',
    },
    screenshots: [
      {
        url: 'https://images.launchbox-app.com/shot1.png',
        cache_key: 'https://images.launchbox-app.com/shot1.png|w=720',
      },
    ],
  },
};

function renderView(manifest: InstalledGameManifest, provider?: 'local' | 'api'): string {
  const preferences = useLibrary.getInitialState().preferences;
  const previous = preferences.aiProvider;
  if (provider) preferences.aiProvider = provider;
  try {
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
          createElement(InstalledGameView, { manifest }),
        ),
      ),
    );
  } finally {
    preferences.aiProvider = previous;
  }
}

describe('InstalledGamePage', () => {
  it('renders retrorb.json metadata and shows Jogar CTA instead of Ver arquivos', () => {
    const html = renderView(SAMPLE_MANIFEST);

    expect(html).toContain('Pokémon FireRed Version');
    expect(html).toContain('Play');
    expect(html).toContain('aria-label="More options"');
    expect(html).toContain('aria-haspopup="menu"');
    expect(html).not.toContain('View files');
    expect(html).not.toContain('>Installed<');
    expect(html).toContain('RO1-testfirered01');
    expect(html).not.toContain('title="RO1-testfirered01"');
    expect(html).toContain('truncate');
    expect(html).toContain('@container');
    expect(html).toContain('@[920px]:');
    expect(html).toContain('Game Freak');
    expect(html).toContain('Screenshots');
  });

  it('mostra status de verificação enquanto o antivírus analisa o jogo', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      antivirus: {
        status: 'scanning',
        engine: 'builtin-clamav-compat',
        engine_version: '1.0.0',
        scanned_at: '2026-12-03T12:00:00Z',
      },
    });
    expect(html).toContain('Scanning for threats…');
    expect(html).not.toContain('>Play<');
  });

  it('troca Play por Keep anyway? quando há risco detectado', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      antivirus: {
        status: 'quarantined',
        threat_name: 'EICAR-Test-Signature',
        engine: 'builtin-clamav-compat',
        quarantine_id: 'q-123',
        sha256: 'deadbeef',
        scanned_at: '2026-12-03T12:00:00Z',
      },
    });
    expect(html).toContain('Risk detected');
    expect(html).toContain('EICAR-Test-Signature');
    expect(html).toContain('Keep anyway?');
    expect(html).not.toContain('>Play<');
  });

  it('restaura o botão Play quando o risco foi aceito pelo usuário', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      antivirus: {
        status: 'accepted_risk',
        threat_name: 'EICAR-Test-Signature',
        engine: 'builtin-clamav-compat',
        scanned_at: '2026-12-03T12:05:00Z',
      },
    });
    expect(html).toContain('Risk accepted');
    expect(html).toContain('Play');
    expect(html).not.toContain('Keep anyway?');
  });

  it('exibe a descrição salva gerada por IA e o seletor Source/AI nos detalhes da biblioteca', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      metadata: {
        ...SAMPLE_MANIFEST.metadata,
        ai_description: '## AI Synopsis\nAn unforgettable Kanto adventure generated by AI.',
        ai_model: 'openai/gpt-oss-120b',
      },
    }, 'api');
    expect(html).toContain('Source');
    expect(html).toContain('AI');
    expect(html).toContain('An unforgettable Kanto adventure generated by AI.');
    expect(html).toContain('openai/gpt-oss-120b');
    expect(html).toContain('Regenerate');
  });

  it('aplica imediatamente a cor de destaque salva em metadata.accent_color na biblioteca', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      metadata: {
        ...SAMPLE_MANIFEST.metadata,
        accent_color: '#d93a2f',
      },
    });
    expect(html).toContain('--retro-accent:#');
  });

  it('renderiza os rótulos no idioma selecionado (en, es, de)', () => {
    const previous = useLibrary.getState().preferences.language;
    const initialPreferences = useLibrary.getInitialState().preferences;
    const initialLanguage = initialPreferences.language;
    const setLanguage = (language: 'pt-BR' | 'en' | 'es' | 'de') => {
      useLibrary.getState().setPreferences({ language });
      initialPreferences.language = language;
    };
    try {
      setLanguage('pt-BR');
      const ptHtml = renderView(SAMPLE_MANIFEST);
      expect(ptHtml).toContain('Jogar</button>');
      expect(ptHtml).toContain('Sobre este jogo');
      expect(ptHtml).toContain('Capturas de tela');

      setLanguage('es');
      const esHtml = renderView(SAMPLE_MANIFEST);
      expect(esHtml).toContain('Jugar</button>');
      expect(esHtml).toContain('Acerca de este juego');

      setLanguage('de');
      const deHtml = renderView(SAMPLE_MANIFEST);
      expect(deHtml).toContain('Spielen</button>');
      expect(deHtml).toContain('Über dieses Spiel');
    } finally {
      initialPreferences.language = initialLanguage;
      useLibrary.getState().setPreferences({ language: previous });
    }
  });

  it('exibe a logo do LaunchBox via proxy cacheado quando os metadados vêm do LaunchBox e oculta quando ausente', () => {
    const withoutLaunchBoxHtml = renderView(SAMPLE_MANIFEST);
    expect(withoutLaunchBoxHtml).not.toContain('gamesdb.launchbox-app.com%2FResources%2FImages%2Flogo.png');

    const withLaunchBoxHtml = renderView({
      ...SAMPLE_MANIFEST,
      metadata: {
        ...SAMPLE_MANIFEST.metadata,
        launchbox_id: 12345,
        metadata_source: 'launchbox',
      },
    });
    expect(withLaunchBoxHtml).toContain('Metadata');
    expect(withLaunchBoxHtml).toContain('>LaunchBox<');
    expect(withLaunchBoxHtml).toContain('aria-label="LaunchBox"');
    expect(withLaunchBoxHtml).not.toContain('>Source</button>');
    expect(withLaunchBoxHtml).toContain('gamesdb.launchbox-app.com%2FResources%2FImages%2Flogo.png');
  });
});
