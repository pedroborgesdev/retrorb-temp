import {
  providerImportResponseSchema,
  providersResponseSchema,
  type ProviderDescriptor,
  type ProviderImportResponse,
  type ProvidersResponse,
} from '../types/contracts';
import { deleteJson, postFormData, postJson, request } from './client';

export const providersApi = {
  list: (signal?: AbortSignal) => request('/providers', {}, providersResponseSchema, signal),
  importFile: (file: File, signal?: AbortSignal): Promise<ProviderImportResponse> => {
    const form = new FormData();
    form.append('file', file);
    return postFormData('/providers/import', form, providerImportResponseSchema, signal);
  },
  importYaml: (yaml: string, filename = 'provider.yaml', signal?: AbortSignal): Promise<ProviderImportResponse> =>
    postJson('/providers/import', { filename, yaml }, providerImportResponseSchema, { signal }),
  reload: (signal?: AbortSignal): Promise<ProvidersResponse> =>
    postJson('/providers/reload', {}, providersResponseSchema, { signal }),
  remove: (id: string, signal?: AbortSignal): Promise<ProvidersResponse> =>
    deleteJson(`/providers/${encodeURIComponent(id)}`, providersResponseSchema, signal),
};

export function fetchProvidersPayload(signal?: AbortSignal): Promise<ProvidersResponse> {
  return providersApi.list(signal);
}

export async function fetchProviders(signal?: AbortSignal): Promise<ProviderDescriptor[]> {
  const response = await providersApi.list(signal);
  return response.providers;
}
