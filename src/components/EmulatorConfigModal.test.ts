import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { t as emulationT } from '../i18n/emulation';
import { useLibrary } from '../store/useLibrary';
import {
  CONFLICT_STRATEGY_OPTIONS,
  EmulatorConfigModal,
  formatPlayTimeSeconds,
  getConflictStrategyOptions,
} from './EmulatorConfigModal';
import { LaunchProgressModal } from './LaunchProgressModal';

describe('EmulatorConfigModal & LaunchProgressModal', () => {
  it('mantém Restaurar progresso anterior como estratégia padrão de conflito', () => {
    expect(CONFLICT_STRATEGY_OPTIONS[0]).toMatchObject({
      strategy: 'restore_existing',
      label: 'Restore previous progress',
      isDefault: true,
    });
    expect(CONFLICT_STRATEGY_OPTIONS.map((o) => o.strategy)).toEqual([
      'restore_existing',
      'import_current',
      'cancel',
    ]);
  });

  it('formata tempo total jogado corretamente', () => {
    expect(formatPlayTimeSeconds(45)).toBe('45s');
    expect(formatPlayTimeSeconds(120)).toBe('2 min');
    expect(formatPlayTimeSeconds(7200)).toBe('2h');
    expect(formatPlayTimeSeconds(5400)).toBe('1h 30min');
  });

  it('renderiza modal de preparação de lançamento com etapas e alerta de BIOS ausente', () => {
    const html = renderToStaticMarkup(
      createElement(
        MemoryRouter,
        null,
        createElement(LaunchProgressModal, {
          title: 'Castlevania SOTN',
          status: {
            game_code: 'RO1-psx001',
            state: 'failed',
            progress_percent: 48,
            current_step: 'Checking BIOS',
            steps: [
              { id: 'identify', label: 'Compatible emulator identified', status: 'done' },
              { id: 'download_runtime', label: 'RetroArch Runtime installed', status: 'done' },
              { id: 'download_core', label: 'Downloading Beetle PSX HW', status: 'error' },
            ],
          },
          errorMessage: 'Required BIOS missing',
          missingFirmware: [
            {
              id: 'scph5501.bin',
              filename: 'scph5501.bin',
              description: 'PlayStation BIOS (NTSC-U)',
              required: true,
              present: false,
              core_ids: ['mednafen_psx_hw'],
            },
          ],
          standaloneNote: null,
          onClose: () => undefined,
          onOpenFolder: () => undefined,
        }),
      ),
    );
    expect(html).toContain('Preparing your game');
    expect(html).toContain('Required BIOS missing');
    expect(html).toContain('scph5501.bin');
    expect(html).toContain('Open BIOS &amp; Firmware');
  });

  it('renderiza modal de configuração do emulador sem falhar no SSR', () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const html = renderToStaticMarkup(
      createElement(
        QueryClientProvider,
        { client },
        createElement(
          MemoryRouter,
          null,
          createElement(EmulatorConfigModal, {
            code: 'RO1-gba001',
            title: 'Pokemon Emerald',
            isRunning: false,
            onClose: () => undefined,
            onSwitched: () => undefined,
          }),
        ),
      ),
    );
    expect(html).toContain('Configure emulator');
    expect(html).toContain('Pokemon Emerald');
  });

  it('traduz opções de conflito e mensagens dos modais ao alternar idioma', () => {
    const prev = useLibrary.getState().preferences.language;
    try {
      useLibrary.getState().setPreferences({ language: 'pt-BR' });
      expect(emulationT('launch.title')).toBe('Preparando seu jogo');
      expect(emulationT('launch.autoLaunchHint')).toBe('O jogo será iniciado automaticamente.');
      expect(getConflictStrategyOptions((k, p) => emulationT(k, p))[0].label).toBe('Restaurar progresso anterior');

      useLibrary.getState().setPreferences({ language: 'es' });
      expect(emulationT('launch.openBiosFirmware')).toBe('Abrir BIOS y Firmware');

      useLibrary.getState().setPreferences({ language: 'de' });
      expect(emulationT('config.title', { title: 'Pokemon Emerald' })).toBe('Emulator konfigurieren · Pokemon Emerald');
      expect(getConflictStrategyOptions((k, p) => emulationT(k, p))[0].label).toBe('Vorherigen Fortschritt wiederherstellen');
    } finally {
      useLibrary.getState().setPreferences({ language: prev });
    }
  });
});
