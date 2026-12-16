import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { catalogApi } from '../api/catalog';
import {
  EXPLORE_MAX_ITEMS,
  isInitialBatchReady,
  shouldAutoFetchMore,
} from '../lib/pagination';
import { useLibrary } from '../store/useLibrary';
import { useProviders } from './useProviders';
import type { CatalogItem, ConsoleEntry, Source, SourceSearchResult } from '../types/contracts';

export function useConsoles() {
  return useQuery({
    queryKey: ['consoles'],
    queryFn: ({ signal }) => catalogApi.consoles(signal),
    staleTime: 5 * 60_000,
    retry: false,
  });
}

export function filterConsolesBySources(
  consoles: readonly ConsoleEntry[] | undefined,
  allowedSources?: readonly Source[] | null,
): ConsoleEntry[] {
  if (!consoles?.length) return [];
  if (allowedSources === undefined || allowedSources === null) {
    return consoles.filter((entry) => entry.providers.length > 0);
  }
  const allowed = new Set(allowedSources);
  return consoles.filter((entry) => entry.providers.some((provider) => allowed.has(provider.name)));
}

export interface CatalogQuerySpec {
  readonly source: Source;
  readonly apiPage: number;
  readonly queryKey: readonly ['search', Source, string, string, number];
}

export function buildCatalogQuerySpecs(
  activeSources: readonly Source[],
  fetchedPagesBySource: Readonly<Record<Source, number>>,
  query: string,
  consoleName: string,
): CatalogQuerySpec[] {
  const specs: CatalogQuerySpec[] = [];
  for (const source of activeSources) {
    const rawCount = fetchedPagesBySource[source] ?? 1;
    const pageCount = Number.isInteger(rawCount) && rawCount > 0 ? rawCount : 1;
    for (let apiPage = 1; apiPage <= pageCount; apiPage += 1) {
      specs.push({
        source,
        apiPage,
        queryKey: ['search', source, query, consoleName, apiPage] as const,
      });
    }
  }
  return specs;
}

export interface PageQuerySnapshot {
  readonly data?: SourceSearchResult;
  readonly error: Error | null;
  readonly isPending: boolean;
  readonly isFetching: boolean;
  readonly isSuccess: boolean;
  readonly refetch: () => Promise<unknown>;
}

export interface SourceQuery {
  readonly source: Source;
  readonly items: CatalogItem[];
  readonly page: number;
  readonly setPage: (nextPage: number) => void;
  readonly isReady: boolean;
  readonly isPending: boolean;
  readonly isFetching: boolean;
  readonly isSuccess: boolean;
  readonly error: Error | null;
  readonly hasNextPage: boolean;
  readonly isFetchNextPageError: boolean;
  readonly fetchNextPage: () => Promise<void>;
  readonly refetch: () => Promise<void>;
}

export interface AggregatedSourceQuery extends SourceQuery {
  readonly shouldPrefetch: boolean;
}

export function aggregateSourceQuery(
  source: Source,
  pageResults: readonly PageQuerySnapshot[],
  options: {
    enabled: boolean;
    uiPage: number;
    setUiPage: (nextPage: number) => void;
    onAdvancePage: () => void;
  },
): AggregatedSourceQuery {
  const seen = new Set<string>();
  const items: CatalogItem[] = [];
  let pagesFetched = 0;
  let lastPageAddedCount = 0;
  let lastLoaded: SourceSearchResult | undefined;

  for (const result of pageResults) {
    if (!result.data) continue;
    pagesFetched += 1;
    lastLoaded = result.data;
    let added = 0;
    for (const item of result.data.results) {
      if (item.url && seen.has(item.url)) continue;
      if (item.url) seen.add(item.url);
      items.push({
        ...item,
        source,
        originalTitle: item.original_title ?? null,
        originalIcon: item.original_icon ?? null,
        launchboxId: item.launchbox_id ?? null,
        starsRate: item.stars_rate ?? null,
        reviewsCount: item.reviews_count ?? null,
        metadataSource: item.metadata_source ?? null,
      });
      added += 1;
    }
    lastPageAddedCount = added;
  }

  const firstResult = pageResults[0];
  const lastResult = pageResults[pageResults.length - 1];
  const isPending = firstResult ? firstResult.isPending : true;
  const isFetching = pageResults.some((result) => result.isFetching);
  const error = lastResult?.error ?? pageResults.find((result) => result.error)?.error ?? null;
  const isSuccess = pagesFetched > 0 && !error;
  const isFetchNextPageError = pageResults.length > 1 && Boolean(lastResult?.error);
  const hasNextPage = Boolean(lastLoaded?.pagination.has_next);

  const isReady = isInitialBatchReady({
    isPending,
    isFetching,
    hasError: Boolean(error),
    hasNextPage,
    loadedUniqueCount: items.length,
    pagesFetched,
    lastPageAddedCount,
    maxItems: EXPLORE_MAX_ITEMS,
  });

  const shouldPrefetch = shouldAutoFetchMore({
    enabled: options.enabled,
    isFetching,
    hasError: Boolean(error),
    hasNextPage,
    loadedUniqueCount: items.length,
    pagesFetched,
    lastPageAddedCount,
    maxItems: EXPLORE_MAX_ITEMS,
  });

  const fetchNextPage = async () => {
    if (isFetchNextPageError && lastResult) {
      await lastResult.refetch();
      return;
    }
    if (!isFetching && hasNextPage) {
      options.onAdvancePage();
    }
  };

  const refetch = async () => {
    const failed = pageResults.filter((result) => Boolean(result.error));
    const targets = failed.length > 0 ? failed : pageResults;
    await Promise.all(targets.map((result) => result.refetch()));
  };

  return {
    source,
    items,
    page: options.uiPage,
    setPage: options.setUiPage,
    isReady,
    isPending,
    isFetching,
    isSuccess,
    error,
    hasNextPage,
    isFetchNextPageError,
    fetchNextPage,
    refetch,
    shouldPrefetch,
  };
}

export function useCatalog(
  query: string,
  selected: readonly Source[],
  consoleName = '',
  consoleSources?: readonly Source[],
): SourceQuery[] {
  const { operationalSourceIds } = useProviders();
  const enabledSources = useLibrary((s) => s.preferences.enabledSources);
  const recordError = useLibrary((s) => s.recordError);
  const clearError = useLibrary((s) => s.clearError);
  const client = useQueryClient();

  const activeSources = useMemo(() => {
    const enabledSet = new Set(enabledSources);
    const selectedSet = new Set(selected);
    const consoleSet = consoleName ? new Set(consoleSources ?? []) : null;
    return operationalSourceIds.filter(
      (source) =>
        enabledSet.has(source) &&
        selectedSet.has(source) &&
        (consoleSet === null || consoleSet.has(source)),
    );
  }, [operationalSourceIds, enabledSources, selected, consoleName, consoleSources]);

  const searchScopeKey = `${query}|${consoleName}`;
  const [fetchedPagesState, setFetchedPagesState] = useState<{
    scopeKey: string;
    counts: Record<Source, number>;
  }>({ scopeKey: searchScopeKey, counts: {} });
  const [uiPageState, setUiPageState] = useState<{
    scopeKey: string;
    pages: Record<Source, number>;
  }>({ scopeKey: searchScopeKey, pages: {} });

  const fetchedPagesBySource = useMemo(
    () => (fetchedPagesState.scopeKey === searchScopeKey ? fetchedPagesState.counts : {}),
    [fetchedPagesState, searchScopeKey],
  );
  const uiPagesBySource = useMemo(
    () => (uiPageState.scopeKey === searchScopeKey ? uiPageState.pages : {}),
    [uiPageState, searchScopeKey],
  );

  const advanceSourcePage = useCallback(
    (source: Source) => {
      setFetchedPagesState((prev) => {
        const base = prev.scopeKey === searchScopeKey ? prev.counts : {};
        const current = base[source] ?? 1;
        return {
          scopeKey: searchScopeKey,
          counts: { ...base, [source]: current + 1 },
        };
      });
    },
    [searchScopeKey],
  );

  const setSourceUiPage = useCallback(
    (source: Source, nextPage: number) => {
      setUiPageState((prev) => {
        const base = prev.scopeKey === searchScopeKey ? prev.pages : {};
        if (base[source] === nextPage && prev.scopeKey === searchScopeKey) return prev;
        return {
          scopeKey: searchScopeKey,
          pages: { ...base, [source]: nextPage },
        };
      });
    },
    [searchScopeKey],
  );

  const searchEnabled = Boolean(query || consoleName);
  const specs = useMemo(
    () => buildCatalogQuerySpecs(activeSources, fetchedPagesBySource, query, consoleName),
    [activeSources, fetchedPagesBySource, query, consoleName],
  );

  const queryResults = useQueries({
    queries: specs.map((spec) => ({
      queryKey: spec.queryKey,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        catalogApi.searchSource(query, spec.source, spec.apiPage, signal, consoleName),
      enabled: searchEnabled,
      staleTime: 5 * 60_000,
      gcTime: 5 * 60_000,
      retry: false,
      refetchOnWindowFocus: false,
    })),
  });

  const aggregated = useMemo(() => {
    const grouped = new Map<Source, PageQuerySnapshot[]>();
    for (let i = 0; i < specs.length; i += 1) {
      const spec = specs[i];
      const result = queryResults[i];
      let list = grouped.get(spec.source);
      if (!list) {
        list = [];
        grouped.set(spec.source, list);
      }
      list.push(result);
    }

    return activeSources.map((source) =>
      aggregateSourceQuery(source, grouped.get(source) ?? [], {
        enabled: searchEnabled,
        uiPage: uiPagesBySource[source] ?? 1,
        setUiPage: (nextPage) => setSourceUiPage(source, nextPage),
        onAdvancePage: () => advanceSourcePage(source),
      }),
    );
  }, [specs, queryResults, activeSources, searchEnabled, uiPagesBySource, setSourceUiPage, advanceSourcePage]);

  const prefetchSourcesKey = aggregated
    .filter((entry) => entry.shouldPrefetch)
    .map((entry) => `${entry.source}:${fetchedPagesBySource[entry.source] ?? 1}`)
    .join(',');

  useEffect(() => {
    if (!prefetchSourcesKey) return;
    const toAdvance = prefetchSourcesKey
      .split(',')
      .map((token) => token.split(':')[0])
      .filter(Boolean);
    if (toAdvance.length === 0) return;
    setFetchedPagesState((prev) => {
      const base = prev.scopeKey === searchScopeKey ? prev.counts : {};
      const next = { ...base };
      for (const source of toAdvance) {
        next[source] = (next[source] ?? 1) + 1;
      }
      return { scopeKey: searchScopeKey, counts: next };
    });
  }, [prefetchSourcesKey, searchScopeKey]);

  const prevActiveRef = useRef<readonly Source[]>([]);
  useEffect(() => {
    const activeSet = new Set(activeSources);
    for (const previous of prevActiveRef.current) {
      if (!activeSet.has(previous)) {
        void client.cancelQueries({ queryKey: ['search', previous, query, consoleName] });
      }
    }
    prevActiveRef.current = activeSources;
  }, [activeSources, client, query, consoleName]);

  const errorStatusRef = useRef<Map<Source, string | null>>(new Map());
  useEffect(() => {
    for (const entry of aggregated) {
      if (entry.error) {
        const message = entry.error.message;
        if (errorStatusRef.current.get(entry.source) !== message) {
          errorStatusRef.current.set(entry.source, message);
          recordError(entry.source, message);
        }
      } else if (entry.isSuccess) {
        if (errorStatusRef.current.get(entry.source) !== null) {
          errorStatusRef.current.set(entry.source, null);
          clearError(entry.source);
        }
      }
    }
  }, [aggregated, recordError, clearError]);

  return aggregated;
}
