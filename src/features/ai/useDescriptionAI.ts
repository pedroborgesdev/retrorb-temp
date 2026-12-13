import { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { aiApi } from '../../api/ai';
import { ApiError } from '../../api/client';
import { localAIApi } from '../../api/localAI';
import { useLibrary } from '../../store/useLibrary';
import { DEFAULT_HF_MODEL, LOCAL_AI_MODEL } from './config';
import type { DescriptionMetadata } from './contracts';

export const LOCAL_AI_STATUS_KEY = ['local-ai-status'] as const;

export function useLocalAIStatus(enabled = true) {
  return useQuery({
    queryKey: LOCAL_AI_STATUS_KEY, queryFn: ({ signal }) => localAIApi.status(signal), enabled,
    staleTime: 10_000, retry: false, refetchOnWindowFocus: false,
    refetchInterval: (query) => query.state.data?.installing ? 1000 : 15_000,
  });
}

interface DescriptionOptions {
  identity: string;
  title: string;
  platform?: string | null;
  sourceDescription?: string | null;
  metadata: DescriptionMetadata;
  ready: boolean;
  savedDescription?: string | null;
  savedModel?: string | null;
}

// Shared by catalog and installed-game pages. Only the viewed game is requested;
// TanStack Query propagates navigation cancellation to the backend queue.
export function useDescriptionAI(options: DescriptionOptions) {
  const preferences = useLibrary((s) => s.preferences);
  const provider = preferences.aiProvider;
  const language = preferences.language;
  const activeModel = provider === 'local' ? LOCAL_AI_MODEL : preferences.hfModel.trim() || DEFAULT_HF_MODEL;
  const localStatus = useLocalAIStatus(provider === 'local');
  const hasHfKey = Boolean(preferences.hfApiKey.trim());
  const savedData = options.savedDescription?.trim() && options.savedModel === activeModel
    ? { available: true as const, description: options.savedDescription, model: activeModel } : undefined;
  const [descriptionMode, setDescriptionMode] = useState<'source' | 'ai'>(() => savedData ? 'ai' : 'source');
  const [hasSwitchedMode, setHasSwitchedMode] = useState(false);
  const [choice, setChoice] = useState<'auto' | 'source' | 'ai'>('auto');
  const [allowServerToken, setAllowServerToken] = useState(false);
  const [regenerating, setRegenerating] = useState(false);
  const forceRefresh = useRef(false);
  const canRequestAi = provider === 'local' || hasHfKey || allowServerToken || Boolean(savedData);
  const inputKey = JSON.stringify([options.identity, options.title, options.platform, options.sourceDescription, options.metadata]);

  useEffect(() => {
    setDescriptionMode('source'); setChoice('auto'); setHasSwitchedMode(false); setAllowServerToken(false); setRegenerating(false);
  }, [options.identity, provider, activeModel]);

  const aiQuery = useQuery({
    queryKey: ['ai-description', provider, activeModel, language, inputKey,
      provider === 'local' ? [localStatus.data?.installed ?? false, localStatus.data?.paused ?? false,
        (localStatus.data?.hardware.available_memory_bytes ?? 0) >= 750 * 1024 * 1024,
        preferences.localAIThreads, preferences.localAIIdleSeconds, preferences.localAIPauseWhileGaming] : null],
    queryFn: ({ signal }) => {
      const refresh = forceRefresh.current; forceRefresh.current = false;
      return aiApi.describeGame({
        provider, gameId: options.identity, language, title: options.title, console: options.platform,
        sourceDescription: options.sourceDescription, metadata: options.metadata,
        apiKey: preferences.hfApiKey, model: activeModel, forceRefresh: refresh,
        localOptions: { threads: preferences.localAIThreads, idle_seconds: preferences.localAIIdleSeconds, pause_while_gaming: preferences.localAIPauseWhileGaming },
      }, signal);
    },
    enabled: Boolean(options.ready && options.title && canRequestAi && (choice === 'ai' || (choice === 'auto' && preferences.aiAutoEnhance))),
    staleTime: Infinity,
    retry: (failureCount, error) => !(error instanceof ApiError) && failureCount < 3,
    refetchOnWindowFocus: false,
  });

  useEffect(() => {
    if (!aiQuery.isFetching) setRegenerating(false);
  }, [aiQuery.isFetching]);

  // Older installed manifests have no input hash. Display their saved text only
  // for the selected model, while the backend rechecks the current input cache.
  // Never seed the new hash cache with these legacy descriptions.
  const displayData = aiQuery.data ?? savedData;
  const isGenerating = (aiQuery.isPending || aiQuery.isFetching) && (!displayData?.available || regenerating);

  useEffect(() => {
    if (choice === 'auto') {
      const shouldShowAi = Boolean(displayData?.available || (preferences.aiAutoEnhance && canRequestAi && aiQuery.isFetching));
      setDescriptionMode(shouldShowAi ? 'ai' : 'source');
    }
  }, [displayData?.available, aiQuery.isFetching, preferences.aiAutoEnhance, canRequestAi, choice]);

  const selectSourceMode = () => { setHasSwitchedMode(true); setChoice('source'); setDescriptionMode('source'); };
  const selectAiMode = () => {
    setHasSwitchedMode(true); setChoice('ai'); setDescriptionMode('ai');
    if ((aiQuery.isError || aiQuery.data?.available === false) && canRequestAi) void aiQuery.refetch();
  };
  const regenerate = () => {
    setRegenerating(true); setChoice('ai'); setDescriptionMode('ai'); forceRefresh.current = true; void aiQuery.refetch();
  };
  const visibleQuery = { ...aiQuery, data: displayData, isError: aiQuery.isError && !displayData?.available, error: displayData?.available ? null : aiQuery.error };
  return { aiQuery: visibleQuery, activeModel, canRequestAi, descriptionMode, hasSwitchedMode, isGenerating, selectSourceMode, selectAiMode, regenerate, setAllowServerToken, localStatus, provider };
}
