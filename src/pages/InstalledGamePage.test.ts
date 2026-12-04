import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { InstalledGameView } from './InstalledGamePage';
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

function renderView(manifest: InstalledGameManifest): string {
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
}

describe('InstalledGamePage', () => {
  it('renders retrorb.json metadata and shows Jogar CTA instead of Ver arquivos', () => {
    const html = renderView(SAMPLE_MANIFEST);

    expect(html).toContain('Pokémon FireRed Version');
    expect(html).toContain('Jogar');
    expect(html).toContain('aria-label="Mais opções"');
    expect(html).toContain('aria-haspopup="menu"');
    expect(html).not.toContain('Ver arquivos');
    expect(html).not.toContain('>Instalado<');
    expect(html).toContain('RO1-testfirered01');
    expect(html).toContain('title="RO1-testfirered01"');
    expect(html).toContain('truncate');
    expect(html).toContain('@container');
    expect(html).toContain('@[920px]:');
    expect(html).toContain('Game Freak');
    expect(html).toContain('Capturas de tela');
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
    expect(html).toContain('Verificando segurança…');
    expect(html).not.toContain('>Jogar<');
  });

  it('troca Jogar por Manter mesmo assim? quando há risco detectado', () => {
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
    expect(html).toContain('Risco detectado');
    expect(html).toContain('EICAR-Test-Signature');
    expect(html).toContain('Manter mesmo assim?');
    expect(html).not.toContain('>Jogar<');
  });

  it('restaura o botão Jogar quando o risco foi aceito pelo usuário', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      antivirus: {
        status: 'accepted_risk',
        threat_name: 'EICAR-Test-Signature',
        engine: 'builtin-clamav-compat',
        scanned_at: '2026-12-03T12:05:00Z',
      },
    });
    expect(html).toContain('Risco aceito');
    expect(html).toContain('Jogar');
    expect(html).not.toContain('Manter mesmo assim?');
  });

  it('exibe a descrição salva gerada por IA e o seletor Fonte/IA nos detalhes da biblioteca', () => {
    const html = renderView({
      ...SAMPLE_MANIFEST,
      metadata: {
        ...SAMPLE_MANIFEST.metadata,
        ai_description: '## Sinopse IA\nUma aventura inesquecível por Kanto gerada pela IA.',
        ai_model: 'openai/gpt-oss-120b',
      },
    });
    expect(html).toContain('Fonte');
    expect(html).toContain('IA');
    expect(html).toContain('Uma aventura inesquecível por Kanto gerada pela IA.');
    expect(html).toContain('openai/gpt-oss-120b');
    expect(html).toContain('Regerar');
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
});
