import { describe, expect, it } from 'vitest';
import { createGroupStabilizerState, stabilizeGroupedGames } from './groupedStabilizer';
import type { GroupedGame, GroupedVariant } from '../types/contracts';

function makeVariant(
  provider: string,
  originalTitle: string,
  url: string,
  icon: string | null = null,
): GroupedVariant {
  return {
    original_title: originalTitle,
    provider,
    provider_label: provider.toUpperCase(),
    url,
    icon,
    console: 'Nintendo DS',
    size: '64 MB',
    downloads: 1000,
  };
}

function makeGroup(
  id: string,
  title: string,
  canonicalQuery: string,
  variants: GroupedVariant[],
  icon: string | null = variants[0]?.icon ?? null,
): GroupedGame {
  const first = variants[0];
  return {
    id,
    title,
    canonical_query: canonicalQuery,
    platform: 'Nintendo DS',
    icon,
    size: first.size,
    downloads: first.downloads,
    metadata_source: {
      provider: first.provider,
      label: first.provider_label,
      policy: 'first_provider',
      note: 'note',
    },
    variants,
    evidence: {
      blocking_key: 'nds|test',
      decision_method: 'structural',
    },
  };
}

describe('groupedStabilizer', () => {
  it('preserva groupKey e metadados iniciais quando um segundo provedor passa a liderar o cluster e preenche campos faltantes', () => {
    const state = createGroupStabilizerState('pokemon|Nintendo DS');

    const batch1 = stabilizeGroupedGames(state, 'pokemon|Nintendo DS', [
      makeGroup(
        'g-banjo-1',
        'Banjo-Kazooie',
        'banjo kazooie',
        [makeVariant('romspure', 'Banjo-Kazooie', 'https://romspure.cc/roms/banjo/', null)],
        null,
      ),
    ]);
    expect(batch1).toHaveLength(1);
    expect(batch1[0].groupKey).toBe('g-banjo-1');
    expect(batch1[0].source).toBe('romspure');
    expect(batch1[0].icon).toBeNull();

    // Novo provedor "romsfun" chega na frente do cluster e traz capa + título variante
    const batch2 = stabilizeGroupedGames(state, 'pokemon|Nintendo DS', [
      makeGroup(
        'g-banjo-recomputed',
        'Banjo Kazooie (USA)',
        'banjo kazooie',
        [
          makeVariant('romsfun', 'Banjo Kazooie (USA)', 'https://romsfun.com/roms/banjo.html', 'https://romsfun.com/banjo.jpg'),
          makeVariant('romspure', 'Banjo-Kazooie', 'https://romspure.cc/roms/banjo/', null),
        ],
        'https://romsfun.com/banjo.jpg',
      ),
    ]);
    expect(batch2).toHaveLength(1);
    expect(batch2[0].groupKey).toBe('g-banjo-1');
    // Metadados primários (source, title, url) permanecem fixos sem flickering; icon faltante é preenchido
    expect(batch2[0].source).toBe('romspure');
    expect(batch2[0].title).toBe('Banjo-Kazooie');
    expect(batch2[0].url).toBe('https://romspure.cc/roms/banjo/');
    expect(batch2[0].icon).toBe('https://romsfun.com/banjo.jpg');
    expect(batch2[0].groupedVariants).toHaveLength(2);
  });

  it('mantém groupKey do item B quando novo item A entra antes na ordenação e limpa ao trocar escopo', () => {
    const state = createGroupStabilizerState('|Nintendo DS');

    const first = stabilizeGroupedGames(state, '|Nintendo DS', [
      makeGroup('g-b', 'Banjo-Kazooie', 'banjo kazooie', [
        makeVariant('romsfun', 'Banjo-Kazooie', 'https://romsfun.com/banjo.html', 'https://romsfun.com/banjo.jpg'),
      ]),
    ]);
    expect(first[0].groupKey).toBe('g-b');

    const second = stabilizeGroupedGames(state, '|Nintendo DS', [
      makeGroup('g-a', 'Advance Wars', 'advance wars', [
        makeVariant('romspure', 'Advance Wars', 'https://romspure.cc/aw/', 'https://romspure.cc/aw.jpg'),
      ]),
      makeGroup('g-b-alt', 'Banjo-Kazooie', 'banjo kazooie', [
        makeVariant('romsfun', 'Banjo-Kazooie', 'https://romsfun.com/banjo.html', 'https://romsfun.com/banjo.jpg'),
      ]),
    ]);
    expect(second.map((item) => item.groupKey)).toEqual(['g-a', 'g-b']);

    const nextScope = stabilizeGroupedGames(state, 'mario|Nintendo DS', [
      makeGroup('g-b-newscope', 'Banjo-Kazooie', 'banjo kazooie', [
        makeVariant('romsfun', 'Banjo-Kazooie', 'https://romsfun.com/banjo.html'),
      ]),
    ]);
    expect(nextScope[0].groupKey).toBe('g-b-newscope');
  });

  it('atualiza metadados do card quando LaunchBox enriquece o grupo preservando fonte/url do provedor', () => {
    const state = createGroupStabilizerState('mario|Nintendo 64');

    const baseGroup = makeGroup(
      'g-sm64',
      'Super Mario 64 (USA)',
      'super mario 64',
      [makeVariant('romsfun', 'Super Mario 64 (USA)', 'https://romsfun.com/sm64.html', 'https://romsfun.com/sm64.jpg')],
      'https://romsfun.com/sm64.jpg',
    );
    const first = stabilizeGroupedGames(state, 'mario|Nintendo 64', [baseGroup]);
    expect(first[0].title).toBe('Super Mario 64 (USA)');
    expect(first[0].metadataSource).toBe('romsfun');

    const enrichedGroup: GroupedGame = {
      ...baseGroup,
      id: 'g-sm64-lb',
      title: 'Super Mario 64',
      icon: 'https://images.launchbox-app.com/sm64-box.jpg',
      launchbox_id: 101,
      stars_rate: 4.8,
      reviews_count: 320,
      metadata_source: {
        provider: 'launchbox',
        label: 'LaunchBox',
        policy: 'launchbox_with_fallback',
        note: 'Enriched',
      },
    };
    const second = stabilizeGroupedGames(state, 'mario|Nintendo 64', [enrichedGroup]);
    expect(second[0].groupKey).toBe('g-sm64');
    expect(second[0].source).toBe('romsfun');
    expect(second[0].url).toBe('https://romsfun.com/sm64.html');
    expect(second[0].title).toBe('Super Mario 64');
    expect(second[0].icon).toBe('https://images.launchbox-app.com/sm64-box.jpg');
    expect(second[0].launchboxId).toBe(101);
    expect(second[0].starsRate).toBe(4.8);
    expect(second[0].metadataSource).toBe('launchbox');
  });
});
