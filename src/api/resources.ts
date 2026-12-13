import { z } from 'zod';
import { deleteJson, request, requestStream } from './client';

export const resourceOperationSchema = z.object({
  stage: z.string(),
  received_bytes: z.number().optional(),
  total_bytes: z.number().optional(),
  percent: z.number().min(0).max(100).optional(),
  result: z.unknown().optional(),
  installed: z.boolean().optional(),
  version: z.string().optional(),
  binary: z.string().optional(),
}).passthrough();
export type ResourceOperationProgress = z.infer<typeof resourceOperationSchema>;
export type ResourceProgressCallback = (progress: ResourceOperationProgress) => void;

export const launchboxStatusSchema = z.object({
  ready: z.boolean(),
  data_dir: z.string().optional(),
  stats: z.object({ games_count: z.number().optional(), database_size_bytes: z.number().optional(), last_updated: z.string().optional() }).passthrough().optional(),
});
export type LaunchBoxStatus = z.infer<typeof launchboxStatusSchema>;

export const flareSolverrStatusSchema = z.object({ installed: z.boolean(), version: z.string(), binary: z.string() });
export type FlareSolverrStatus = z.infer<typeof flareSolverrStatusSchema>;

export const clamAVStatusSchema = z.object({ installed: z.boolean(), active: z.boolean(), version: z.string(), database_version: z.string(), binary: z.string() });
export type ClamAVStatus = z.infer<typeof clamAVStatusSchema>;

export const antivirusEngineStatusSchema = z.object({
  enabled: z.boolean(), engine: z.string(), engine_version: z.string(), database_version: z.string(),
  available: z.boolean(), workers: z.number(), quarantine_dir: z.string(),
});
export type AntivirusEngineStatus = z.infer<typeof antivirusEngineStatusSchema>;

export const resourceMutationSchema = flareSolverrStatusSchema;

export const resourcesApi = {
  launchboxStatus: (signal?: AbortSignal) => request('/metadata/launchbox/stats', {}, launchboxStatusSchema, signal),
  refreshLaunchbox: (forceDownload = false, onProgress?: ResourceProgressCallback, signal?: AbortSignal) =>
    requestStream('/metadata/launchbox/refresh/stream', {}, resourceOperationSchema, (event, payload) => { if (event === 'progress') onProgress?.(payload); }, signal, { method: 'POST', body: { force_download: forceDownload } }),
  antivirusStatus: (signal?: AbortSignal) => request('/antivirus/status', {}, antivirusEngineStatusSchema, signal),
  flareSolverrStatus: (signal?: AbortSignal) => request('/resources/flaresolverr', {}, flareSolverrStatusSchema, signal),
  clamAVStatus: (signal?: AbortSignal) => request('/resources/clamav', {}, clamAVStatusSchema, signal),
  installFlareSolverr: (onProgress?: ResourceProgressCallback, signal?: AbortSignal) =>
    requestStream('/resources/flaresolverr/install', {}, resourceOperationSchema, (event, payload) => { if (event === 'progress') onProgress?.(payload); }, signal, { method: 'POST', body: {} }),
  removeFlareSolverr: () => deleteJson('/resources/flaresolverr', resourceMutationSchema),
  installClamAV: (onProgress?: ResourceProgressCallback, signal?: AbortSignal) =>
    requestStream('/resources/clamav/install', {}, resourceOperationSchema, (event, payload) => { if (event === 'progress') onProgress?.(payload); }, signal, { method: 'POST', body: {} }),
  removeClamAV: () => deleteJson('/resources/clamav', z.object({ installed: z.boolean(), active: z.boolean() }).passthrough()),
};
