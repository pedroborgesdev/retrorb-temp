import { aiDescriptionResponseSchema } from '../types/contracts';
import { postJson } from './client';
import { DEFAULT_HF_MODEL, type AIProvider } from '../features/ai/config';
import type { DescriptionMetadata } from '../features/ai/contracts';

export { DEFAULT_HF_MODEL, HF_MODEL_PRESETS } from '../features/ai/config';

export interface DescribeGameRequest {
  provider?: AIProvider;
  gameId?: string;
  language?: string;
  metadata?: DescriptionMetadata;
  localOptions?: { threads: number; idle_seconds: number; pause_while_gaming: boolean };
  apiKey?: string;
  model?: string;
  title: string;
  console?: string | null;
  sourceDescription?: string | null;
  forceRefresh?: boolean;
}

export const aiApi = {
  describeGame(request: DescribeGameRequest, signal?: AbortSignal) {
    const provider = request.provider ?? 'local';
    const trimmedKey = request.apiKey?.trim();
    const trimmedModel = request.model?.trim() || DEFAULT_HF_MODEL;
    return postJson(
      '/ai/describe',
      {
        provider,
        ...(provider === 'api' ? { model: trimmedModel } : { local_options: request.localOptions }),
        game_id: request.gameId,
        ...(request.language ? { language: request.language } : {}),
        metadata: request.metadata,
        title: request.title,
        console: request.console ?? null,
        source_description: request.sourceDescription ?? null,
        ...(request.forceRefresh ? { force_refresh: true } : {}),
      },
      aiDescriptionResponseSchema,
      {
        signal,
        headers: provider === 'api' && trimmedKey ? { 'X-HF-Token': trimmedKey } : undefined,
      },
    );
  },
};
