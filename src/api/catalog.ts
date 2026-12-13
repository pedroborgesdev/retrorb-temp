import {
  consoleCatalogSchema,
  gameResponseSchema,
  groupResponseSchema,
  launchboxGameResponseSchema,
  romRefSchema,
  searchResponseSchema,
  type GameResponse,
  type SearchResult,
  type Source,
} from '../types/contracts';
import { catalogT } from '../i18n/catalog';
import { postJson, request, requestStream, ApiError } from './client';

export type GameStreamStage = 'details' | 'downloads' | 'done';

const ROM_CODE_PATTERN = /^RO[12]-[A-Za-z0-9_-]{8,240}$/;

export function isRomCode(value: string): boolean {
  return ROM_CODE_PATTERN.test(value.trim());
}

export type GameLookupHint = {
  title?: string | null;
  platform?: string | null;
  launchboxId?: number | null;
};

function buildGameQueryParams(source: Source, url: string, hint?: GameLookupHint): Record<string, string> {
  const params: Record<string, string> = { source, url };
  if (hint?.title && hint.title.trim()) params.title = hint.title.trim();
  if (hint?.platform && hint.platform.trim()) params.platform = hint.platform.trim();
  if (hint?.launchboxId && hint.launchboxId > 0) params.launchbox_id = String(hint.launchboxId);
  return params;
}

function buildLaunchBoxGameParams(hint: GameLookupHint): Record<string, string> {
  const params: Record<string, string> = {};
  if (hint.title && hint.title.trim()) params.title = hint.title.trim();
  if (hint.platform && hint.platform.trim()) params.platform = hint.platform.trim();
  if (hint.launchboxId && hint.launchboxId > 0) params.launchbox_id = String(hint.launchboxId);
  return params;
}

export const catalogApi = {
  consoles: (signal?: AbortSignal) => request('/consoles', {}, consoleCatalogSchema, signal),
  search: (query: string, source?: Source, page = 1, signal?: AbortSignal, consoleName = '') =>
    request('/search', { q: query, page: String(page), ...(source ? { source } : {}), ...(consoleName ? { console: consoleName } : {}) }, searchResponseSchema, signal),
  async searchSource(query: string, source: Source, page = 1, signal?: AbortSignal, consoleName = '') {
    const response = await this.search(query, source, page, signal, consoleName);
    const result = response.sources[source];
    if (!result) throw new ApiError(catalogT('api.sourceMissingFromResponse'));
    if (result.error) throw new ApiError(result.error);
    return result;
  },
  game: (source: Source, url: string, signal?: AbortSignal, hint?: GameLookupHint) =>
    request('/game', buildGameQueryParams(source, url, hint), gameResponseSchema, signal),
  gameStream: (
    source: Source,
    url: string,
    onProgress?: (stage: GameStreamStage, data: GameResponse) => void,
    signal?: AbortSignal,
    hint?: GameLookupHint,
  ) => requestStream<GameResponse, GameStreamStage>('/game', buildGameQueryParams(source, url, hint), gameResponseSchema, onProgress, signal),
  launchboxGame: (hint: GameLookupHint, signal?: AbortSignal) =>
    request('/metadata/launchbox/game', buildLaunchBoxGameParams(hint), launchboxGameResponseSchema, signal),
  groupResults: (
    payload: {
      console?: string;
      items: Array<{ provider: Source; provider_label?: string; result: SearchResult }>;
    },
    signal?: AbortSignal,
  ) => postJson('/search/group', payload, groupResponseSchema, { signal }),
  resolveRomCode: (code: string, signal?: AbortSignal) =>
    request(`/roms/${encodeURIComponent(code.trim())}`, {}, romRefSchema, signal),
};
