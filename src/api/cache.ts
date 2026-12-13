import { z } from 'zod';
import { postJson, request } from './client';

export const cacheStatsSchema = z.object({
  enabled: z.boolean(),
  dir: z.string().optional().default(''),
  total_bytes: z.number().int().nonnegative().optional().default(0),
  database_bytes: z.number().int().nonnegative().optional().default(0),
  kv_entries: z.number().int().nonnegative().optional().default(0),
  search_entries: z.number().int().nonnegative().optional().default(0),
  game_meta_entries: z.number().int().nonnegative().optional().default(0),
  ai_entries: z.number().int().nonnegative().optional().default(0),
  thumb_entries: z.number().int().nonnegative().optional().default(0),
  thumb_bytes: z.number().int().nonnegative().optional().default(0),
});
export type CacheStats = z.infer<typeof cacheStatsSchema>;
export type CacheScope = 'all' | 'thumbs' | 'data' | 'search' | 'game_meta' | 'ai_desc';

export function formatCacheBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 KB';
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export const cacheApi = {
  stats: (signal?: AbortSignal) => request('/cache/stats', {}, cacheStatsSchema, signal),
  clear: (scope: CacheScope = 'all', signal?: AbortSignal) =>
    postJson('/cache/clear', { scope }, cacheStatsSchema, { signal }),
};
