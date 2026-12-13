import { z } from 'zod';
import { t as emulationT } from '../i18n/emulation';
import { apiUrl, ApiError, deleteJson, postFormData, postJson, putJson, request } from './client';

export const emulationEnvironmentSchema = z.object({
  os: z.string(),
  arch: z.string(),
  libretro_os: z.string().optional(),
  libretro_arch: z.string().optional(),
  core_extension: z.string().optional(),
  runtime_artifact: z.string().optional(),
  supported: z.boolean(),
  unsupported_note: z.string().optional(),
});
export type EmulationEnvironment = z.infer<typeof emulationEnvironmentSchema>;

export const runtimeVersionSchema = z.object({
  version: z.string(),
  build_id: z.string(),
  install_key: z.string(),
  channel: z.string(),
  installed: z.boolean(),
  preferred: z.boolean(),
  available: z.boolean(),
  download_url: z.string().optional(),
  binary_path: z.string().optional(),
  install_dir: z.string().optional(),
  sha256: z.string().optional(),
  size_bytes: z.number().nonnegative(),
  linked_games: z.number().int().nonnegative(),
  installed_at: z.string().optional(),
  release_date: z.string().optional(),
  os: z.string(),
  arch: z.string(),
  is_repairable: z.boolean().optional(),
  legacy_note: z.string().optional(),
});
export type RuntimeVersionInfo = z.infer<typeof runtimeVersionSchema>;

export const runtimeStatusResponseSchema = z.object({
  environment: emulationEnvironmentSchema,
  current_version: z.string().optional(),
  preferred_version_key: z.string().optional(),
  latest_available: z.string().optional(),
  disk_usage_bytes: z.number().nonnegative(),
  last_updated_at: z.string().optional(),
  last_checked_at: z.string().optional(),
  installed_versions: z.array(runtimeVersionSchema).nullable().transform((v) => v ?? []),
  available_versions: z.array(runtimeVersionSchema).nullable().transform((v) => v ?? []),
  assets_installed: z.boolean(),
  core_info_installed: z.boolean(),
  autoconfig_installed: z.boolean(),
});
export type RuntimeStatusResponse = z.infer<typeof runtimeStatusResponseSchema>;

export const coreVersionSchema = z.object({
  core_id: z.string(),
  version: z.string(),
  build_id: z.string(),
  install_key: z.string(),
  channel: z.string(),
  installed: z.boolean(),
  preferred: z.boolean(),
  available: z.boolean(),
  manual: z.boolean().optional(),
  download_url: z.string().optional(),
  core_path: z.string().optional(),
  install_dir: z.string().optional(),
  sha256: z.string().optional(),
  crc32: z.string().optional(),
  size_bytes: z.number().nonnegative(),
  linked_games: z.number().int().nonnegative(),
  game_codes: z.array(z.string()).nullable().optional(),
  installed_at: z.string().optional(),
  release_date: z.string().optional(),
  os: z.string(),
  arch: z.string(),
  unavailable: z.boolean().optional(),
  note: z.string().optional(),
});
export type CoreVersionInfo = z.infer<typeof coreVersionSchema>;

export const firmwareRequirementSchema = z.object({
  id: z.string(),
  filename: z.string(),
  description: z.string(),
  required: z.boolean(),
  is_directory: z.boolean().optional(),
  download_url: z.string().optional(),
  auto_downloadable: z.boolean().optional(),
  expected_sha256: z.string().optional(),
  expected_md5: z.string().optional(),
  present: z.boolean(),
  hash_match: z.boolean().nullable().optional(),
  path: z.string().optional(),
  actual_sha256: z.string().optional(),
  size_bytes: z.number().nonnegative().optional(),
  imported_at: z.string().optional(),
  custom_imported: z.boolean().optional(),
  core_ids: z.array(z.string()).nullable().transform((v) => v ?? []),
  platforms: z.array(z.string()).nullable().optional(),
  dependent_games: z.array(z.string()).nullable().optional(),
});
export type FirmwareRequirement = z.infer<typeof firmwareRequirementSchema>;

export const coreSummarySchema = z.object({
  id: z.string(),
  display_name: z.string(),
  description: z.string(),
  platforms: z.array(z.string()).nullable().transform((v) => v ?? []),
  extensions: z.array(z.string()).nullable().optional(),
  latest_version: z.string().optional(),
  latest_build_id: z.string().optional(),
  preferred_install_key: z.string().optional(),
  installed: z.boolean(),
  update_available: z.boolean(),
  installed_count: z.number().int().nonnegative(),
  linked_games: z.number().int().nonnegative(),
  disk_usage_bytes: z.number().nonnegative(),
  supports_saves: z.boolean().nullable().optional(),
  supports_savestates: z.boolean().nullable().optional(),
  requires_firmware: z.boolean(),
  firmware_missing: z.boolean(),
  firmware: z.array(firmwareRequirementSchema).nullable().optional(),
  os_supported: z.boolean(),
  os_note: z.string().optional(),
  versions: z.array(coreVersionSchema).nullable().optional(),
});
export type CoreSummary = z.infer<typeof coreSummarySchema>;

export const emulationCoresResponseSchema = z.object({
  environment: emulationEnvironmentSchema,
  cores: z.array(coreSummarySchema).nullable().transform((v) => v ?? []),
  offline_notice: z.string().optional(),
});
export type EmulationCoresResponse = z.infer<typeof emulationCoresResponseSchema>;

export const coreVersionsResponseSchema = z.object({
  core: coreSummarySchema,
  installed_versions: z.array(coreVersionSchema).nullable().transform((v) => v ?? []),
  available_versions: z.array(coreVersionSchema).nullable().transform((v) => v ?? []),
  preferred_version_key: z.string().optional(),
  offline_notice: z.string().optional(),
});
export type CoreVersionsResponse = z.infer<typeof coreVersionsResponseSchema>;

export const emulationStorageResponseSchema = z.object({
  emulators_dir: z.string(),
  total_bytes: z.number().nonnegative(),
  runtimes_bytes: z.number().nonnegative(),
  cores_bytes: z.number().nonnegative(),
  assets_config_bytes: z.number().nonnegative(),
  firmware_bytes: z.number().nonnegative(),
  runtime_count: z.number().int().nonnegative(),
  core_version_count: z.number().int().nonnegative(),
  firmware_count: z.number().int().nonnegative(),
});
export type EmulationStorageResponse = z.infer<typeof emulationStorageResponseSchema>;

export const emulationUpdateItemSchema = z.object({
  kind: z.string(),
  id: z.string(),
  name: z.string(),
  current_version: z.string().optional(),
  current_build_id: z.string().optional(),
  available_version: z.string(),
  available_build_id: z.string(),
  download_url: z.string().optional(),
  update_available: z.boolean(),
});

export const emulationUpdatesResponseSchema = z.object({
  checked_at: z.string(),
  offline: z.boolean(),
  message: z.string().optional(),
  runtime_update: emulationUpdateItemSchema.nullable().optional(),
  core_updates: z.array(emulationUpdateItemSchema).nullable().transform((v) => v ?? []),
  installed_runtime: runtimeVersionSchema.nullable().optional(),
  installed_cores: z.array(coreVersionSchema).nullable().optional(),
  preserved_count: z.number().int().nonnegative(),
});
export type EmulationUpdatesResponse = z.infer<typeof emulationUpdatesResponseSchema>;

export const firmwareCatalogResponseSchema = z.object({
  firmware_dir: z.string(),
  items: z.array(firmwareRequirementSchema).nullable().transform((v) => v ?? []),
  disk_bytes: z.number().nonnegative(),
});
export type FirmwareCatalogResponse = z.infer<typeof firmwareCatalogResponseSchema>;

export const gameEmulationManifestSchema = z.object({
  schemaVersion: z.number().int(),
  gameId: z.string(),
  platform: z.string(),
  emulationEngine: z.string(),
  content: z.object({
    filename: z.string(),
    relativePath: z.string(),
    sha256: z.string().optional(),
  }),
  runtime: z.object({
    id: z.string().optional(),
    name: z.string(),
    version: z.string(),
    buildId: z.string().optional(),
    sha256: z.string().optional(),
  }),
  core: z.object({
    id: z.string().optional(),
    name: z.string(),
    version: z.string(),
    buildId: z.string().optional(),
    sha256: z.string().optional(),
  }),
  environment: z.object({
    os: z.string(),
    architecture: z.string(),
  }),
  paths: z.object({
    configuration: z.string(),
    saves: z.string(),
    saveStates: z.string(),
    coreOptions: z.string(),
  }),
  firmware: z.array(z.string()).nullable().transform((v) => v ?? []),
  statistics: z.object({
    launchCount: z.number().int().nonnegative(),
    totalPlayTimeSeconds: z.number().nonnegative(),
  }),
  createdAt: z.string(),
  lastPlayedAt: z.string().optional(),
});

export const gameProfileSummarySchema = z.object({
  profile_id: z.string(),
  active: z.boolean(),
  manifest: gameEmulationManifestSchema,
  save_file_count: z.number().int().nonnegative(),
  save_state_count: z.number().int().nonnegative(),
  saves_bytes: z.number().nonnegative(),
  has_own_saves: z.boolean(),
  core_installed: z.boolean(),
  runtime_installed: z.boolean(),
  missing_note: z.string().optional(),
});
export type GameProfileSummary = z.infer<typeof gameProfileSummarySchema>;

export const gameProfilesResponseSchema = z.object({
  game_code: z.string(),
  title: z.string(),
  platform: z.string(),
  emulation_supported: z.boolean(),
  recommended_engine: z.string(),
  engine_note: z.string().optional(),
  recommended_core_id: z.string().optional(),
  active_profile_id: z.string().optional(),
  profiles: z.array(gameProfileSummarySchema).nullable().transform((v) => v ?? []),
  compatible_cores: z.array(coreSummarySchema).nullable().transform((v) => v ?? []),
  missing_firmware: z.array(firmwareRequirementSchema).nullable().optional(),
});
export type GameProfilesResponse = z.infer<typeof gameProfilesResponseSchema>;

export const saveConflictDetailsSchema = z.object({
  conflict: z.boolean(),
  target_profile_id: z.string(),
  existing_profile: gameProfileSummarySchema,
  source_profile_id: z.string().optional(),
  source_saves_count: z.number().int().nonnegative(),
  source_states_count: z.number().int().nonnegative(),
  default_strategy: z.string(),
  message: z.string(),
});
export type SaveConflictDetails = z.infer<typeof saveConflictDetailsSchema>;

export const switchGameProfileResponseSchema = z.object({
  status: z.string(),
  active_profile_id: z.string().optional(),
  profile: z
    .object({
      profile_id: z.string(),
      manifest: gameEmulationManifestSchema,
    })
    .optional(),
  copied_saves: z.number().int().nonnegative().optional(),
  copied_states: z.number().int().nonnegative().optional(),
  backup_dir: z.string().optional(),
  conflict: saveConflictDetailsSchema.nullable().optional(),
});
export type SwitchGameProfileResponse = z.infer<typeof switchGameProfileResponseSchema>;

export const emulationStepStatusSchema = z.object({
  id: z.string(),
  label: z.string(),
  status: z.enum(['pending', 'active', 'done', 'error']),
  detail: z.string().optional(),
  progress_percent: z.number().optional(),
});
export type EmulationStepStatus = z.infer<typeof emulationStepStatusSchema>;

export const gameEmulationStatusSchema = z.object({
  game_code: z.string(),
  state: z.enum([
    'idle',
    'preparing',
    'downloading',
    'extracting',
    'validating',
    'launching',
    'running',
    'stopping',
    'failed',
  ]),
  engine: z.string().optional(),
  profile_id: z.string().optional(),
  core_id: z.string().optional(),
  core_name: z.string().optional(),
  core_version: z.string().optional(),
  runtime_version: z.string().optional(),
  pid: z.number().optional(),
  started_at: z.string().optional(),
  ended_at: z.string().optional(),
  exit_code: z.number().nullable().optional(),
  total_play_time_seconds: z.number().nonnegative().optional(),
  progress_percent: z.number().optional(),
  current_step: z.string().optional(),
  steps: z.array(emulationStepStatusSchema).nullable().optional(),
  logs: z.array(z.string()).nullable().optional(),
  error: z.string().optional(),
  missing_firmware: z.array(firmwareRequirementSchema).nullable().optional(),
});
export type GameEmulationStatus = z.infer<typeof gameEmulationStatusSchema>;

export const emulationEventSchema = z.object({
  type: z.string(),
  timestamp: z.string(),
  game_code: z.string().optional(),
  component_kind: z.string().optional(),
  component_id: z.string().optional(),
  install_key: z.string().optional(),
  state: z.string().optional(),
  message: z.string().optional(),
  progress_percent: z.number().optional(),
  received_bytes: z.number().optional(),
  total_bytes: z.number().optional(),
  game_status: gameEmulationStatusSchema.nullable().optional(),
  error: z.string().optional(),
});
export type EmulationEvent = z.infer<typeof emulationEventSchema>;

export const supportBundleInfoSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string(),
  filename: z.string(),
  approx_size_mb: z.number().int().nonnegative(),
  required: z.boolean(),
  installed: z.boolean(),
  size_bytes: z.number().nonnegative().optional(),
  updated_at: z.string().optional(),
  path: z.string().optional(),
});
export type SupportBundleInfo = z.infer<typeof supportBundleInfoSchema>;

export const supportBundlesResponseSchema = z.object({
  bundles: z.array(supportBundleInfoSchema).nullable().transform((v) => v ?? []),
});
export type SupportBundlesResponse = z.infer<typeof supportBundlesResponseSchema>;

export class EmulationConflictError extends ApiError {
  constructor(
    message: string,
    public readonly conflict: SaveConflictDetails,
  ) {
    super(message, 409);
    this.name = 'EmulationConflictError';
  }
}

export class MissingFirmwareError extends ApiError {
  constructor(
    message: string,
    public readonly missingFirmware: FirmwareRequirement[],
    public readonly gameStatus?: GameEmulationStatus,
  ) {
    super(message, 400);
    this.name = 'MissingFirmwareError';
  }
}

export const emulationApi = {
  getStorage: (signal?: AbortSignal) =>
    request('/emulation/storage', {}, emulationStorageResponseSchema, signal),
  getRuntimes: (signal?: AbortSignal) =>
    request('/emulation/runtimes', {}, runtimeStatusResponseSchema, signal),
  installRuntime: (
    payload: { version?: string; build_id?: string; install_key?: string; set_preferred?: boolean; repair?: boolean } = {},
    signal?: AbortSignal,
  ) => postJson('/emulation/runtime/install', payload, runtimeVersionSchema, { signal }),
  setPreferredRuntime: (installKey: string, signal?: AbortSignal) =>
    putJson('/emulation/runtime/preferred', { install_key: installKey }, runtimeStatusResponseSchema, { signal }),
  uninstallRuntime: (installKey: string, signal?: AbortSignal) =>
    deleteJson(`/emulation/runtimes/${encodeURIComponent(installKey)}`, z.object({ status: z.string() }), signal),

  listCores: (refresh = false, signal?: AbortSignal) =>
    request('/emulation/cores', refresh ? { refresh: 'true' } : {}, emulationCoresResponseSchema, signal),
  listCoreVersions: (coreId: string, refresh = false, signal?: AbortSignal) =>
    request(
      `/emulation/cores/${encodeURIComponent(coreId)}/versions`,
      refresh ? { refresh: 'true' } : {},
      coreVersionsResponseSchema,
      signal,
    ),
  installCore: (
    coreId: string,
    payload: { version?: string; build_id?: string; install_key?: string; set_preferred?: boolean } = {},
    signal?: AbortSignal,
  ) => postJson(`/emulation/cores/${encodeURIComponent(coreId)}/install`, payload, coreVersionSchema, { signal }),
  setPreferredCoreVersion: (coreId: string, installKey: string, signal?: AbortSignal) =>
    putJson(`/emulation/cores/${encodeURIComponent(coreId)}/preferred`, { install_key: installKey }, coreVersionsResponseSchema, { signal }),
  importCoreBinary: (coreId: string, file: File, signal?: AbortSignal) => {
    const fd = new FormData();
    fd.append('file', file);
    return postFormData(`/emulation/cores/${encodeURIComponent(coreId)}/import`, fd, coreVersionSchema, signal);
  },
  uninstallCoreVersion: (coreId: string, versionKey: string, signal?: AbortSignal) =>
    deleteJson(
      `/emulation/cores/${encodeURIComponent(coreId)}/versions/${encodeURIComponent(versionKey)}`,
      z.object({ status: z.string() }),
      signal,
    ),

  checkUpdates: (signal?: AbortSignal) =>
    postJson('/emulation/updates/check', {}, emulationUpdatesResponseSchema, { signal }),
  installUpdates: (payload: { include_runtime?: boolean; core_ids?: string[] } = {}, signal?: AbortSignal) =>
    postJson('/emulation/updates/install', payload, emulationUpdatesResponseSchema, { signal }),

  listFirmware: (signal?: AbortSignal) =>
    request('/emulation/firmware', {}, firmwareCatalogResponseSchema, signal),
  importFirmware: (file: File, targetPath?: string, signal?: AbortSignal) => {
    const fd = new FormData();
    fd.append('file', file);
    if (targetPath && targetPath.trim() !== '') {
      fd.append('target_path', targetPath.trim());
    }
    return postFormData('/emulation/firmware/import', fd, firmwareRequirementSchema, signal);
  },
  deleteFirmware: (filename: string, signal?: AbortSignal) => {
    const encodedPath = filename
      .split('/')
      .filter(Boolean)
      .map((seg) => encodeURIComponent(seg))
      .join('/');
    return deleteJson(`/emulation/firmware/${encodedPath}`, z.object({ status: z.string() }), signal);
  },

  getGameProfiles: (code: string, signal?: AbortSignal) =>
    request(`/games/${encodeURIComponent(code)}/emulation/profiles`, {}, gameProfilesResponseSchema, signal),
  switchGameProfile: async (
    code: string,
    payload: {
      core_id: string;
      core_version?: string;
      core_build_id?: string;
      core_install_key?: string;
      runtime_version?: string;
      runtime_install_key?: string;
      conflict_strategy?: 'restore_existing' | 'import_current' | 'cancel';
    },
    signal?: AbortSignal,
  ): Promise<SwitchGameProfileResponse> => {
    const url = apiUrl(`/games/${encodeURIComponent(code)}/emulation/profile`);
    const res = await fetch(url, {
      method: 'PUT',
      signal,
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const body: unknown = await res.json().catch(() => null);
    if (res.status === 409) {
      const parsedConflict = switchGameProfileResponseSchema.safeParse(body);
      if (parsedConflict.success && parsedConflict.data.conflict) {
        throw new EmulationConflictError(parsedConflict.data.conflict.message, parsedConflict.data.conflict);
      }
      const msg =
        body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
          ? body.error
          : emulationT('api.switchConflict');
      throw new ApiError(msg, 409);
    }
    if (!res.ok) {
      const msg =
        body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
          ? body.error
          : emulationT('api.switchError', { status: res.status });
      throw new ApiError(msg, res.status);
    }
    const parsed = switchGameProfileResponseSchema.safeParse(body);
    if (!parsed.success) {
      throw new ApiError(emulationT('api.switchUnexpectedResponse'), res.status);
    }
    return parsed.data;
  },
  launchGame: async (
    code: string,
    options?: { welcome_banner_png?: string; viewport_aspect?: number },
    signal?: AbortSignal,
  ): Promise<GameEmulationStatus> => {
    const url = apiUrl(`/games/${encodeURIComponent(code)}/emulation/launch`);
    const res = await fetch(url, {
      method: 'POST',
      signal,
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify(options ?? {}),
    });
    const body: unknown = await res.json().catch(() => null);
    if (!res.ok) {
      const msg =
        body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
          ? body.error
          : emulationT('api.launchError', { status: res.status });
      const missingRaw =
        body && typeof body === 'object' && 'missing_firmware' in body ? body.missing_firmware : null;
      const parsedMissing = z.array(firmwareRequirementSchema).safeParse(missingRaw);
      const parsedStatus =
        body && typeof body === 'object' && 'status' in body
          ? gameEmulationStatusSchema.safeParse(body.status)
          : null;
      if (parsedMissing.success && parsedMissing.data.length > 0) {
        throw new MissingFirmwareError(msg, parsedMissing.data, parsedStatus?.success ? parsedStatus.data : undefined);
      }
      throw new ApiError(msg, res.status);
    }
    const parsed = gameEmulationStatusSchema.safeParse(body);
    if (!parsed.success) {
      throw new ApiError(emulationT('api.launchUnexpectedResponse'), res.status);
    }
    return parsed.data;
  },
  stopGame: (code: string, force = false, signal?: AbortSignal) =>
    postJson(`/games/${encodeURIComponent(code)}/emulation/stop`, { force }, gameEmulationStatusSchema, { signal }),
  getGameStatus: (code: string, signal?: AbortSignal) =>
    request(`/games/${encodeURIComponent(code)}/emulation/status`, {}, gameEmulationStatusSchema, signal),

  listSupportBundles: (signal?: AbortSignal) =>
    request('/emulation/bundles', {}, supportBundlesResponseSchema, signal),
  installSupportBundle: (bundleId: string, signal?: AbortSignal) =>
    postJson(`/emulation/bundles/${encodeURIComponent(bundleId)}/install`, {}, supportBundleInfoSchema, { signal }),
};

export function subscribeEmulationEvents(onEvent: (evt: EmulationEvent) => void): () => void {
  if (typeof window === 'undefined' || typeof EventSource === 'undefined') {
    return () => undefined;
  }
  const es = new EventSource(apiUrl('/emulation/events'));
  const handler = (raw: MessageEvent) => {
    try {
      const json: unknown = JSON.parse(String(raw.data));
      const parsed = emulationEventSchema.safeParse(json);
      if (parsed.success) {
        onEvent(parsed.data);
      }
    } catch {
      // Ignore malformed SSE frames.
    }
  };
  for (const name of ['game_status', 'install_progress', 'update_progress', 'storage_updated', 'message']) {
    es.addEventListener(name, handler as EventListener);
  }
  return () => es.close();
}
