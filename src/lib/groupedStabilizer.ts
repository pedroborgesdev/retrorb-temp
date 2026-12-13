import { pickOriginalCoverUrl } from './dominantColor';
import { safeUrl } from './format';
import type { CatalogItem, GroupedGame, Source } from '../types/contracts';

export interface StabilizedGroupEntry {
  readonly source: Source;
  readonly title: string | null;
  readonly url: string | null;
  readonly icon: string | null;
  readonly originalIcon: string | null;
  readonly console: string | null;
  readonly size: string | null;
  readonly downloads: number | null;
  readonly launchboxId: number | null;
  readonly starsRate: number | null;
  readonly reviewsCount: number | null;
  readonly metadataSource: string | null;
}

export interface GroupStabilizerState {
  scopeKey: string;
  byVariantKey: Map<string, string>;
  byCanonicalKey: Map<string, string>;
  snapshots: Map<string, StabilizedGroupEntry>;
}

export function createGroupStabilizerState(scopeKey = ''): GroupStabilizerState {
  return {
    scopeKey,
    byVariantKey: new Map<string, string>(),
    byCanonicalKey: new Map<string, string>(),
    snapshots: new Map<string, StabilizedGroupEntry>(),
  };
}

function buildVariantKey(provider: string, url: string | null, originalTitle: string): string {
  return `${provider}:${url ?? originalTitle}`;
}

function buildCanonicalKey(platform: string | null, canonicalQuery: string): string {
  return `${(platform ?? '').trim().toLowerCase()}|${canonicalQuery.trim().toLowerCase()}`;
}

function pickUniqueKey(baseKey: string, used: Set<string>): string {
  if (!used.has(baseKey)) return baseKey;
  let suffix = 2;
  while (used.has(`${baseKey}#${suffix}`)) {
    suffix += 1;
  }
  return `${baseKey}#${suffix}`;
}

function resolveStableGroupKey(
  state: GroupStabilizerState,
  group: GroupedGame,
  variantKeys: readonly string[],
  canonicalKey: string,
  usedInBatch: Set<string>,
): string {
  for (const variantKey of variantKeys) {
    const known = state.byVariantKey.get(variantKey);
    if (known && !usedInBatch.has(known)) {
      return known;
    }
  }
  const byCanonical = state.byCanonicalKey.get(canonicalKey);
  if (byCanonical && !usedInBatch.has(byCanonical)) {
    return byCanonical;
  }
  return pickUniqueKey(group.id, usedInBatch);
}

/**
 * Stabilizes grouped search results across progressive updates so existing cards keep their React/FLIP
 * identity (`groupKey`) and primary metadata even when newly arrived providers join a cluster or reorder.
 */
export function stabilizeGroupedGames(
  state: GroupStabilizerState,
  scopeKey: string,
  groups: readonly GroupedGame[],
): CatalogItem[] {
  if (state.scopeKey !== scopeKey) {
    state.scopeKey = scopeKey;
    state.byVariantKey.clear();
    state.byCanonicalKey.clear();
    state.snapshots.clear();
  }

  const usedInBatch = new Set<string>();
  const items: CatalogItem[] = [];

  for (const group of groups) {
    const variantKeys = group.variants.map((variant) =>
      buildVariantKey(variant.provider, variant.url, variant.original_title),
    );
    const canonicalKey = buildCanonicalKey(group.platform, group.canonical_query);
    const groupKey = resolveStableGroupKey(state, group, variantKeys, canonicalKey, usedInBatch);
    usedInBatch.add(groupKey);

    const firstValid = group.variants.find((variant) => safeUrl(variant.url)) ?? group.variants[0];
    const incomingMetaSource = group.metadata_source.provider === 'launchbox' ? 'launchbox' : group.metadata_source.provider;
    const incomingOriginalIcon = pickOriginalCoverUrl(...group.variants.map((v) => v.icon), group.icon);
    const incoming: StabilizedGroupEntry = {
      source: firstValid?.provider ?? group.metadata_source.provider,
      title: group.title || null,
      url: firstValid?.url ?? null,
      icon: group.icon ?? firstValid?.icon ?? null,
      originalIcon: incomingOriginalIcon,
      console: group.platform ?? firstValid?.console ?? null,
      size: group.size ?? firstValid?.size ?? null,
      downloads: group.downloads ?? firstValid?.downloads ?? null,
      launchboxId: group.launchbox_id ?? null,
      starsRate: group.stars_rate ?? null,
      reviewsCount: group.reviews_count ?? null,
      metadataSource: incomingMetaSource,
    };

    const previous = state.snapshots.get(groupKey);
    const upgradeToLaunchBox = previous != null && previous.metadataSource !== 'launchbox' && incomingMetaSource === 'launchbox';
    const merged: StabilizedGroupEntry = previous
      ? {
          source: previous.source,
          title: upgradeToLaunchBox ? (incoming.title ?? previous.title) : (previous.title ?? incoming.title),
          url: previous.url ?? incoming.url,
          icon: upgradeToLaunchBox ? (incoming.icon ?? previous.icon) : (previous.icon ?? incoming.icon),
          originalIcon: previous.originalIcon ?? incoming.originalIcon,
          console: previous.console ?? incoming.console,
          size: previous.size ?? incoming.size,
          downloads: previous.downloads ?? incoming.downloads,
          launchboxId: incoming.launchboxId ?? previous.launchboxId,
          starsRate: incoming.starsRate ?? previous.starsRate,
          reviewsCount: incoming.reviewsCount ?? previous.reviewsCount,
          metadataSource: incomingMetaSource === 'launchbox' ? 'launchbox' : (previous.metadataSource ?? incoming.metadataSource),
        }
      : incoming;

    state.snapshots.set(groupKey, merged);
    for (const variantKey of variantKeys) {
      state.byVariantKey.set(variantKey, groupKey);
    }
    if (canonicalKey !== '|') {
      state.byCanonicalKey.set(canonicalKey, groupKey);
    }

    items.push({
      source: merged.source,
      title: merged.title,
      url: merged.url,
      icon: merged.icon,
      originalIcon: merged.originalIcon,
      console: merged.console,
      size: merged.size,
      downloads: merged.downloads,
      groupKey,
      groupedVariants: group.variants,
      canonicalQuery: group.canonical_query,
      launchboxId: merged.launchboxId,
      starsRate: merged.starsRate,
      reviewsCount: merged.reviewsCount,
      metadataSource: merged.metadataSource,
    });
  }

  return items;
}
