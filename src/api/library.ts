import { z } from 'zod';
import {
  downloadTaskSchema,
  installPrepareResponseSchema,
  installedGameManifestSchema,
  installedGamesResponseSchema,
  type Game,
  type Source,
} from '../types/contracts';
import { deleteJson, postJson, request } from './client';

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
  saveInstalledAccent: (code: string, accentColor: string, signal?: AbortSignal) =>
    postJson(`/library/installed/${encodeURIComponent(code)}/accent`, { accent_color: accentColor }, installedGameManifestSchema, { signal }),
  rescanInstalled: (code: string, signal?: AbortSignal) =>
    postJson(`/library/installed/${encodeURIComponent(code)}/antivirus/rescan`, {}, installedGameManifestSchema, { signal }),
  keepRiskyInstalled: (code: string, signal?: AbortSignal) =>
    postJson(`/library/installed/${encodeURIComponent(code)}/antivirus/keep`, { accept_risk: true }, installedGameManifestSchema, { signal }),
  discardQuarantinedInstalled: (code: string, signal?: AbortSignal) =>
    deleteJson(`/library/installed/${encodeURIComponent(code)}/antivirus/discard`, z.object({ status: z.string() }), signal),
  uninstallInstalled: (
    code: string,
    signalOrOpts?: AbortSignal | { keepSaves?: boolean; signal?: AbortSignal },
  ) => {
    const opts =
      signalOrOpts && 'keepSaves' in signalOrOpts
        ? signalOrOpts
        : { signal: signalOrOpts as AbortSignal | undefined, keepSaves: false };
    const qs = opts.keepSaves ? '?keep_saves=true' : '';
    return deleteJson(
      `/library/installed/${encodeURIComponent(code)}${qs}`,
      z.object({ status: z.string(), keep_saves: z.boolean().optional() }),
      opts.signal,
    );
  },
  openInstalledFolder: (code: string, signal?: AbortSignal) =>
    postJson(`/library/installed/${encodeURIComponent(code)}/open-folder`, {}, z.object({ status: z.string(), path: z.string() }), { signal }),
  startDownload: (payload: RegisterInstalledPayload, signal?: AbortSignal) =>
    postJson('/library/downloads', payload, downloadTaskSchema, { signal }),
  listDownloads: (signal?: AbortSignal) =>
    request('/library/downloads', {}, serverDownloadsListSchema, signal),
  pauseDownload: (id: string, signal?: AbortSignal) =>
    postJson(`/library/downloads/${encodeURIComponent(id)}/pause`, {}, downloadTaskSchema, { signal }),
  resumeDownload: (id: string, signal?: AbortSignal) =>
    postJson(`/library/downloads/${encodeURIComponent(id)}/resume`, {}, downloadTaskSchema, { signal }),
  cancelDownload: (id: string, signal?: AbortSignal) =>
    postJson(`/library/downloads/${encodeURIComponent(id)}/cancel`, {}, downloadTaskSchema, { signal }),
  retryDownload: (id: string, signal?: AbortSignal) =>
    postJson(`/library/downloads/${encodeURIComponent(id)}/retry`, {}, downloadTaskSchema, { signal }),
};
