import { useQuery } from '@tanstack/react-query';
import { libraryApi } from '../api/library';
import type { LibraryEntry } from '../store/useLibrary';
import type { CatalogItem, Game, InstalledGameManifest } from '../types/contracts';

export const INSTALLED_GAMES_QUERY_KEY = ['installed-games'] as const;

export function manifestToCatalogItem(manifest: InstalledGameManifest): CatalogItem {
  const icon = manifest.images.icon?.url ?? manifest.images.box_3d?.url ?? null;
  return {
    source: manifest.source,
    title: manifest.title || manifest.metadata.name || manifest.code,
    url: manifest.game_url ?? null,
    icon,
    console: manifest.console || null,
    size: manifest.metadata.size ?? manifest.files[0]?.size_label ?? null,
    downloads: manifest.metadata.downloads ?? null,
    launchboxId: manifest.metadata.launchbox_id ?? null,
    starsRate: manifest.metadata.stars_rate ?? null,
    reviewsCount: manifest.metadata.reviews_count ?? null,
    metadataSource: manifest.metadata.metadata_source ?? null,
    installedCode: manifest.code,
    installDir: manifest.install_dir,
  };
}

export function manifestToGame(manifest: InstalledGameManifest): Game {
  return {
    name: manifest.metadata.name ?? manifest.title,
    description: manifest.metadata.description ?? null,
    release_date: manifest.metadata.release_date ?? null,
    reviews_count: manifest.metadata.reviews_count ?? null,
    stars_rate: manifest.metadata.stars_rate ?? null,
    publisher: manifest.metadata.publisher ?? null,
    regions: manifest.metadata.regions ?? null,
    icon: manifest.images.icon?.url ?? null,
    box_3d: manifest.images.box_3d?.url ?? null,
    banner: manifest.images.banner?.url ?? null,
    background: manifest.images.background?.url ?? null,
    clear_logo: manifest.images.clear_logo?.url ?? null,
    screenshots: manifest.images.screenshots?.map((s) => s.url) ?? null,
    downloads: manifest.files.map((f) => ({
      filename: f.filename,
      type: null,
      size: f.size_label ?? null,
      download_url: null,
      provider: manifest.source,
      provider_label: manifest.source_label ?? null,
      code: manifest.code,
    })),
    developer: manifest.metadata.developer ?? null,
    genres: manifest.metadata.genres ?? null,
    esrb: manifest.metadata.esrb ?? null,
    max_players: manifest.metadata.max_players ?? null,
    cooperative: manifest.metadata.cooperative ?? null,
    launchbox_id: manifest.metadata.launchbox_id ?? null,
    metadata_source: manifest.metadata.metadata_source ?? null,
  };
}

export function useInstalledGames() {
  return useQuery({
    queryKey: INSTALLED_GAMES_QUERY_KEY,
    queryFn: ({ signal }) => libraryApi.listInstalled(signal),
    staleTime: 30_000,
    retry: false,
  });
}

export function useInstalledGame(code: string | undefined) {
  const cleanCode = (code ?? '').trim();
  return useQuery({
    queryKey: ['installed-game', cleanCode] as const,
    queryFn: ({ signal }) => libraryApi.getInstalled(cleanCode, signal),
    enabled: cleanCode.length > 0,
    staleTime: 30_000,
    retry: false,
  });
}

export interface LibraryDisplayItem extends CatalogItem {
  entryId?: string;
  addedAt: string;
}

export function mergeLibraryItems(
  entries: readonly LibraryEntry[],
  installed: readonly InstalledGameManifest[],
  favoritesOnly = false,
): LibraryDisplayItem[] {
  const installedBySourceUrl = new Map<string, InstalledGameManifest>();
  for (const manifest of installed) {
    if (manifest.game_url) {
      installedBySourceUrl.set(`${manifest.source}\0${manifest.game_url}`, manifest);
    }
  }

  if (favoritesOnly) {
    return entries
      .filter((entry) => entry.favorite)
      .map((entry) => {
        const matched = entry.url ? installedBySourceUrl.get(`${entry.source}\0${entry.url}`) : undefined;
        if (matched) {
          return {
            ...manifestToCatalogItem(matched),
            entryId: entry.id,
            addedAt: entry.addedAt,
          };
        }
        return {
          ...entry,
          entryId: entry.id,
          addedAt: entry.addedAt,
        };
      });
  }

  const out: LibraryDisplayItem[] = [];
  const seenKeys = new Set<string>();
  const entryByKey = new Map<string, LibraryEntry>();
  for (const entry of entries) {
    if (entry.url) entryByKey.set(`${entry.source}\0${entry.url}`, entry);
  }

  for (const manifest of installed) {
    const key = manifest.game_url ? `${manifest.source}\0${manifest.game_url}` : '';
    if (key) seenKeys.add(key);
    const matchingEntry = key ? entryByKey.get(key) : undefined;
    out.push({
      ...manifestToCatalogItem(manifest),
      entryId: matchingEntry?.id,
      addedAt: manifest.installed_at || manifest.updated_at || matchingEntry?.addedAt || '',
    });
  }

  for (const entry of entries) {
    if (!entry.inLibrary) continue;
    const key = entry.url ? `${entry.source}\0${entry.url}` : '';
    if (key && seenKeys.has(key)) continue;
    out.push({
      ...entry,
      entryId: entry.id,
      addedAt: entry.addedAt,
    });
  }

  return out;
}
