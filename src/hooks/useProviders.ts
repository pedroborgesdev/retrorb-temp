import { useCallback, useEffect, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { fetchProvidersPayload } from '../api/providers';
import {
  FALLBACK_PROVIDERS,
  getSourceDomain,
  getSourceLabel,
  getSourceLogo,
  getSourcePalette,
  getSourceTexture,
  getSourceThemeTokens,
  isProviderOperational,
  type ProviderThemeTokens,
} from '../config/providers';
import { useLibrary } from '../store/useLibrary';
import type {
  ProviderDescriptor,
  ProvidersResponse,
  Source,
  SourcePalette,
  SourceTexture,
} from '../types/contracts';

export const PROVIDERS_QUERY_KEY = ['providers'] as const;

const EMPTY_SOURCE_FILES: Readonly<Record<string, string>> = {};

export interface ProvidersView {
  providers: readonly ProviderDescriptor[];
  sourceIds: readonly Source[];
  operationalSourceIds: readonly Source[];
  importDir: string;
  sourceFiles: Readonly<Record<string, string>>;
  isDiscovered: boolean;
  isLoading: boolean;
  isError: boolean;
  error: Error | null;
  refetch: () => void;
  getProvider: (source: Source) => ProviderDescriptor | undefined;
  isAvailable: (source: Source) => boolean;
  isOperational: (source: Source) => boolean;
  getLabel: (source: Source) => string;
  getDomain: (source: Source) => string | undefined;
  getPalette: (source: Source) => SourcePalette;
  getTexture: (source: Source) => SourceTexture;
  getThemeTokens: (source: Source) => ProviderThemeTokens;
  getLogo: (source: Source) => string | undefined;
}

export function useProviders(): ProvidersView {
  const query = useQuery<ProvidersResponse | readonly ProviderDescriptor[]>({
    queryKey: PROVIDERS_QUERY_KEY,
    queryFn: ({ signal }) => fetchProvidersPayload(signal),
    staleTime: 5 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  });

  const reconcileProviders = useLibrary((s) => s.reconcileProviders);
  const captchaApiKey = useLibrary((s) => s.preferences.captchaApiKey);
  const isDiscovered = query.isSuccess;

  const { providers, importDir, sourceFiles } = useMemo(() => {
    if (!isDiscovered || !query.data) {
      return {
        providers: FALLBACK_PROVIDERS,
        importDir: '',
        sourceFiles: EMPTY_SOURCE_FILES,
      };
    }
    if (Array.isArray(query.data)) {
      return {
        providers: query.data,
        importDir: '',
        sourceFiles: EMPTY_SOURCE_FILES,
      };
    }
    const payload = query.data as ProvidersResponse;
    return {
      providers: payload.providers,
      importDir: payload.import_dir ?? '',
      sourceFiles: payload.source_files ?? EMPTY_SOURCE_FILES,
    };
  }, [isDiscovered, query.data]);

  useEffect(() => {
    if (isDiscovered) {
      reconcileProviders(providers);
    }
  }, [isDiscovered, providers, reconcileProviders]);

  const byId = useMemo(() => {
    const map = new Map<Source, ProviderDescriptor>();
    for (const provider of providers) {
      map.set(provider.id, provider);
    }
    return map;
  }, [providers]);

  const sourceIds = useMemo(() => providers.map((provider) => provider.id), [providers]);
  const operationalSourceIds = useMemo(
    () => providers.filter((provider) => isProviderOperational(provider, captchaApiKey)).map((provider) => provider.id),
    [providers, captchaApiKey],
  );

  const getProvider = useCallback((source: Source) => byId.get(source), [byId]);
  const isAvailable = useCallback((source: Source) => byId.has(source), [byId]);
  const isOperational = useCallback((source: Source) => {
    const provider = byId.get(source);
    return provider ? isProviderOperational(provider, captchaApiKey) : false;
  }, [byId, captchaApiKey]);
  const getLabel = useCallback((source: Source) => getSourceLabel(source, providers), [providers]);
  const getDomain = useCallback((source: Source) => getSourceDomain(source, providers), [providers]);
  const getPalette = useCallback((source: Source) => getSourcePalette(source, providers), [providers]);
  const getTexture = useCallback((source: Source) => getSourceTexture(source, providers), [providers]);
  const getThemeTokens = useCallback((source: Source) => getSourceThemeTokens(source, providers), [providers]);
  const getLogo = useCallback((source: Source) => getSourceLogo(source, providers), [providers]);
  const refetch = useCallback(() => { void query.refetch(); }, [query]);

  return {
    providers,
    sourceIds,
    operationalSourceIds,
    importDir,
    sourceFiles,
    isDiscovered,
    isLoading: query.isPending,
    isError: query.isError,
    error: query.error,
    refetch,
    getProvider,
    isAvailable,
    isOperational,
    getLabel,
    getDomain,
    getPalette,
    getTexture,
    getThemeTokens,
    getLogo,
  };
}
