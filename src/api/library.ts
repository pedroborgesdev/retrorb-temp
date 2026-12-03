import { z } from 'zod';
import {
  downloadTaskSchema,
  installPrepareResponseSchema,
  installedGameManifestSchema,
  installedGamesResponseSchema,
  type Game,
  type Source,
} from '../types/contracts';
import { postJson, request } from './client';

export interface InstallPreparePayload {
  source: Source;
  game_url: string;
  file_index: number;
  filename: string;
  console?: string | null;
  code?: string | null;
}

export interface RegisterInstalledPayload {
  code?: string;
  console?: string | null;
  source: Source;
  source_label?: string;
  game_url: string;
  file_index: number;
  title: string;
  icon?: string | null;
  filename: string;
  file_path?: string;
  size_bytes?: number;
  size_label?: string | null;
  downloads?: number | null;
  game?: Game;
}

const serverDownloadsListSchema = z.object({
  downloads: z.array(downloadTaskSchema),
});

export const libraryApi = {
  prepareInstall: (payload: InstallPreparePayload, signal?: AbortSignal) =>
    postJson('/library/prepare', payload, installPrepareResponseSchema, { signal }),
  registerInstalled: (payload: RegisterInstalledPayload, signal?: AbortSignal) =>
    postJson('/library/register', payload, installedGameManifestSchema, { signal }),
  listInstalled: (signal?: AbortSignal) =>
    request('/library/installed', {}, installedGamesResponseSchema, signal),
  getInstalled: (code: string, signal?: AbortSignal) =>
    request(`/library/installed/${encodeURIComponent(code)}`, {}, installedGameManifestSchema, signal),
  startDownload: (payload: RegisterInstalledPayload, signal?: AbortSignal) =>
    postJson('/library/downloads', payload, downloadTaskSchema, { signal }),
  listDownloads: (signal?: AbortSignal) =>
    request('/library/downloads', {}, serverDownloadsListSchema, signal),
  cancelDownload: (id: string, signal?: AbortSignal) =>
    postJson(`/library/downloads/${encodeURIComponent(id)}/cancel`, {}, downloadTaskSchema, { signal }),
};
