import { afterEach, describe, expect, it, vi } from 'vitest';
import { catalogApi, isRomCode, type GameStreamStage } from './catalog';

describe('isRomCode', () => {
  it('detecta códigos RO1 e RO2 válidos mesmo com espaços ao redor', () => {
    expect(isRomCode('RO1-AbCdEfGhIj1234')).toBe(true);
    expect(isRomCode('  RO1-aB_9-xyz123  ')).toBe(true);
    expect(isRomCode('RO2-AbCdEfGhIj123456')).toBe(true);
  });

  it('rejeita buscas comuns e formatos inválidos', () => {
    expect(isRomCode('pokemon fire red')).toBe(false);
    expect(isRomCode('RO1-short')).toBe(false);
    expect(isRomCode('RO3-AbCdEfGhIj1234')).toBe(false);
    expect(isRomCode('RO1-abc$123456')).toBe(false);
  });
});

describe('catalogApi.gameStream', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const baseGame = {
    name: 'Chrono Trigger',
    description: 'RPG clássico',
    release_date: '1995',
    reviews_count: 10,
    stars_rate: 4.9,
    publisher: 'Square',
    regions: ['USA'],
    icon: null,
    screenshots: null,
    downloads: null,
  };

  it('processa eventos SSE progressivos em múltiplos chunks na ordem esperada', async () => {
    const encoder = new TextEncoder();
    const detailsPayload = JSON.stringify({ source: 'romsfun', label: 'RomsFun', game: baseGame });
    const downloadsPayload = JSON.stringify({
      source: 'romsfun',
      label: 'RomsFun',
      game: {
        ...baseGame,
        downloads: [{ filename: 'chrono.zip', type: 'ZIP', size: '4 MB', download_url: null, code: null }],
      },
    });
    const donePayload = JSON.stringify({
      source: 'romsfun',
      label: 'RomsFun',
      game: {
        ...baseGame,
        downloads: [
          {
            filename: 'chrono.zip',
            type: 'ZIP',
            size: '4 MB',
            download_url: 'https://files.romsfun.com/chrono.zip',
            code: 'RO1-AbCdEfGhIj1234',
          },
        ],
      },
    });

    const fullStream =
      `event: details\ndata: ${detailsPayload}\n\n` +
      `event: downloads\ndata: ${downloadsPayload}\n\n` +
      `event: done\ndata: ${donePayload}\n\n`;

    const mid = Math.floor(fullStream.length / 2);
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(fullStream.slice(0, mid)));
        controller.enqueue(encoder.encode(fullStream.slice(mid)));
        controller.close();
      },
    });

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'text/event-stream; charset=utf-8' },
      }),
    );

    const stages: GameStreamStage[] = [];
    const urlsPerStage: Array<string | null | undefined> = [];
    const finalResp = await catalogApi.gameStream(
      'romsfun',
      'https://romsfun.com/roms/snes/chrono.html',
      (stage, data) => {
        stages.push(stage);
        urlsPerStage.push(data.game.downloads?.[0]?.download_url);
      },
    );

    expect(stages).toEqual(['details', 'downloads', 'done']);
    expect(urlsPerStage).toEqual([undefined, null, 'https://files.romsfun.com/chrono.zip']);
    expect(finalResp.game.downloads?.[0]?.code).toBe('RO1-AbCdEfGhIj1234');
  });

  it('aceita fallback JSON (ex.: mocks de E2E) e dispara evento done', async () => {
    const jsonResp = {
      source: 'romsfun',
      label: 'RomsFun',
      game: {
        ...baseGame,
        downloads: [{ filename: 'chrono.zip', type: 'ZIP', size: '4 MB', download_url: 'https://files.romsfun.com/chrono.zip' }],
      },
    };

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify(jsonResp), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const stages: GameStreamStage[] = [];
    const result = await catalogApi.gameStream(
      'romsfun',
      'https://romsfun.com/roms/snes/chrono.html',
      (stage) => stages.push(stage),
    );

    expect(stages).toEqual(['done']);
    expect(result.game.name).toBe('Chrono Trigger');
  });

  it('agrupa resultados por similaridade via POST /api/search/group', async () => {
    const groupResp = {
      metadata_policy: 'none',
      metadata_note: '',
      groups: [
        {
          id: 'g1',
          title: 'Pokémon Sapphire Version',
          canonical_query: 'pokemon sapphire version',
          platform: 'Game Boy Advance',
          icon: null,
          size: '16 MB',
          downloads: 1200,
          metadata_source: {
            provider: 'none',
            label: '',
            policy: 'none',
            note: '',
          },
          variants: [
            {
              original_title: 'Pokémon Sapphire Version (USA)',
              provider: 'romsfun',
              provider_label: 'RomsFun',
              url: 'https://romsfun.com/roms/gba/sapphire.html',
              icon: null,
              console: 'Game Boy Advance',
              size: '16 MB',
              downloads: 1200,
              region: 'USA',
              tags: ['USA'],
            },
            {
              original_title: 'Pokemon Saphire',
              provider: 'romspure',
              provider_label: 'RomsPure',
              url: 'https://romspure.cc/roms/gba/saphire/',
              icon: null,
              console: 'Game Boy Advance',
              size: '16 MB',
              downloads: 800,
              region: null,
              tags: [],
            },
          ],
          evidence: {
            blocking_key: 'platform:game boy advance',
            decision_method: 'structural_and_reciprocal',
            adaptive_threshold: null,
            pairs: [],
          },
        },
      ],
    };

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify(groupResp), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const parsed = await catalogApi.groupResults({
      console: 'Game Boy Advance',
      items: [
        {
          provider: 'romsfun',
          provider_label: 'RomsFun',
          result: {
            title: 'Pokémon Sapphire Version (USA)',
            url: 'https://romsfun.com/roms/gba/sapphire.html',
            icon: null,
            console: 'Game Boy Advance',
            size: '16 MB',
            downloads: 1200,
          },
        },
      ],
    });

    expect(parsed.metadata_policy).toBe('none');
    expect(parsed.groups).toHaveLength(1);
    expect(parsed.groups[0].variants).toHaveLength(2);
    expect(parsed.groups[0].canonical_query).toBe('pokemon sapphire version');
  });

  it('consulta detalhes canônicos do LaunchBox via GET /api/metadata/launchbox/game sem depender de provedor', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          found: true,
          game: {
            ...baseGame,
            developer: 'Nintendo EAD',
            genres: ['Platform'],
            launchbox_id: 101,
            metadata_source: 'launchbox',
            downloads: null,
          },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const resp = await catalogApi.launchboxGame({
      title: 'Super Mario 64',
      platform: 'Nintendo 64',
      launchboxId: 101,
    });

    const calledURL = String(fetchSpy.mock.calls[0]?.[0] ?? '');
    expect(calledURL).toContain('/metadata/launchbox/game');
    expect(calledURL).toContain('launchbox_id=101');
    expect(resp.found).toBe(true);
    expect(resp.game?.name).toBe('Chrono Trigger');
  });

  it('envia title, platform e launchbox_id na consulta /api/game e valida resposta enriquecida pelo LaunchBox', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          source: 'romsfun',
          label: 'RomsFun',
          game: {
            ...baseGame,
            developer: 'Square',
            genres: ['Role-Playing'],
            esrb: 'E10+',
            max_players: 1,
            cooperative: false,
            launchbox_id: 4242,
            metadata_source: 'launchbox',
            downloads: [],
          },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const resp = await catalogApi.game('romsfun', 'https://romsfun.com/roms/snes/chrono.html', undefined, {
      title: 'Chrono Trigger',
      platform: 'Super Nintendo Entertainment System',
      launchboxId: 4242,
    });

    const calledURL = String(fetchSpy.mock.calls[0]?.[0] ?? '');
    expect(calledURL).toContain('title=Chrono+Trigger');
    expect(calledURL).toContain('platform=Super+Nintendo+Entertainment+System');
    expect(calledURL).toContain('launchbox_id=4242');
    expect(resp.game.launchbox_id).toBe(4242);
    expect(resp.game.metadata_source).toBe('launchbox');
    expect(resp.game.genres).toEqual(['Role-Playing']);
  });
});
