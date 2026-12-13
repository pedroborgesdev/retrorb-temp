import { deleteJson, postJson, request } from './client';
import { localAIStatusSchema } from '../features/ai/contracts';

export const localAIApi = {
  status: (signal?: AbortSignal) => request('/ai/local/status', {}, localAIStatusSchema, signal),
  install: () => postJson('/ai/local/install', {}, localAIStatusSchema),
  stop: () => postJson('/ai/local/stop', {}, localAIStatusSchema),
  uninstall: () => deleteJson('/ai/local', localAIStatusSchema),
  configure: (options: { threads: number; idle_seconds: number; pause_while_gaming: boolean }) => postJson('/ai/local/settings', options, localAIStatusSchema),
};
