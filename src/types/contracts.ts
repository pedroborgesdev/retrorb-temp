import { z } from 'zod';
import {
  FALLBACK_PROVIDERS,
  SOURCE_ID_PATTERN,
  SOURCE_PALETTES,
  SOURCE_TEXTURES,
  isValidSource,
  providerDescriptorSchema,
  providerImportResponseSchema,
  providersResponseSchema,
  sourceDomains,
  sourceLabels,
  sourcePaletteSchema,
  sourceSchema,
  sourceTextureSchema,
  sources,
  type ProviderDescriptor,
  type ProviderImportResponse,
  type ProvidersResponse,
  type Source,
  type SourcePalette,
  type SourceTexture,
} from '../config/providers';

export {
  FALLBACK_PROVIDERS,
  SOURCE_ID_PATTERN,
  SOURCE_PALETTES,
  SOURCE_TEXTURES,
  isValidSource,
  providerDescriptorSchema,
  providerImportResponseSchema,
  providersResponseSchema,
  sourceDomains,
  sourceLabels,
  sourcePaletteSchema,
  sourceSchema,
  sourceTextureSchema,
  sources,
  type ProviderDescriptor,
  type ProviderImportResponse,
  type ProvidersResponse,
  type Source,
  type SourcePalette,
  type SourceTexture,
};
const text = z.string().nullable();
const number = z.number().finite().nonnegative().nullable();
export const searchResultSchema = z.object({
  title: text,
  original_title: z.string().nullable().optional(),
  url: text,
  icon: text,
  original_icon: z.string().nullable().optional(),
  console: text,
  size: text,
  downloads: number,
  launchbox_id: z.number().int().positive().nullable().optional(),
  stars_rate: z.number().finite().nonnegative().nullable().optional(),
  reviews_count: z.number().int().nonnegative().nullable().optional(),
  release_date: z.string().nullable().optional(),
  developer: z.string().nullable().optional(),
  publisher: z.string().nullable().optional(),
  genres: z.array(z.string()).nullable().optional(),
  metadata_source: z.string().nullable().optional(),
});
export type SearchResult = z.infer<typeof searchResultSchema>;
export const sourceSearchSchema = z.object({
  label: z.string(), results: z.array(searchResultSchema), error: text,
  pagination: z.object({ page: z.number().int().positive(), has_next: z.boolean() }),
});
export type SourceSearchResult = z.infer<typeof sourceSearchSchema>;
export const searchResponseSchema = z.object({
  query: z.string(), sources: z.record(z.string(), sourceSearchSchema),
  groups: z.array(z.lazy(() => groupedGameSchema)).optional(),
});
export type SearchResponse = z.infer<typeof searchResponseSchema>;
export const downloadSchema = z.object({
  filename: text, type: text, size: text, download_url: text,
  availability_reason: z.enum(['cloudflare_challenge']).optional(),
  can_resolve_challenge: z.boolean().optional(),
  provider: sourceSchema.optional(),
  provider_label: z.string().nullable().optional(),
  code: z.string().nullable().optional(),
});
export type Download = z.infer<typeof downloadSchema>;

export const groupedVariantSchema = z.object({
  original_title: z.string(),
  provider: sourceSchema,
  provider_label: z.string(),
  url: text,
  icon: text,
  console: text,
  size: text,
  downloads: number,
  region: z.string().nullable().optional(),
  tags: z.array(z.string()).optional(),
});
export type GroupedVariant = z.infer<typeof groupedVariantSchema>;

export const groupMetadataSourceSchema = z.object({
  provider: z.string(),
  label: z.string(),
  policy: z.string(),
  note: z.string(),
});
export type GroupMetadataSource = z.infer<typeof groupMetadataSourceSchema>;

export const algorithmMetricsSchema = z.object({
  damerau_levenshtein: z.number(),
  tfidf_cosine: z.number(),
  ngram_jaccard: z.number(),
  token_sort: z.number(),
  token_set: z.number(),
  jaro_winkler: z.number(),
  combined: z.number(),
});

export const pairEvidenceSchema = z.object({
  left_title: z.string(),
  right_title: z.string(),
  reason: z.string(),
  metrics: algorithmMetricsSchema,
});

export const similarityEvidenceSchema = z.object({
  blocking_key: z.string(),
  decision_method: z.string(),
  adaptive_threshold: z.number().nullable().optional(),
  pairs: z.array(pairEvidenceSchema).optional(),
});

export const groupedGameSchema = z.object({
  id: z.string(),
  title: z.string(),
  canonical_query: z.string(),
  platform: text,
  icon: text,
  size: text,
  downloads: number,
  launchbox_id: z.number().int().positive().nullable().optional(),
  stars_rate: z.number().finite().nonnegative().nullable().optional(),
  reviews_count: z.number().int().nonnegative().nullable().optional(),
  release_date: z.string().nullable().optional(),
  developer: z.string().nullable().optional(),
  publisher: z.string().nullable().optional(),
  genres: z.array(z.string()).nullable().optional(),
  metadata_source: groupMetadataSourceSchema,
  variants: z.array(groupedVariantSchema),
  evidence: similarityEvidenceSchema,
});
export type GroupedGame = z.infer<typeof groupedGameSchema>;

export const groupResponseSchema = z.object({
  metadata_policy: z.string(),
  metadata_note: z.string(),
  groups: z.array(groupedGameSchema),
});
export type GroupResponse = z.infer<typeof groupResponseSchema>;
export const romRefSchema = z.object({
  code: z.string(),
  source: sourceSchema,
  label: z.string(),
  game_url: z.string(),
  file_index: z.number().int().nonnegative(),
});
export type RomRef = z.infer<typeof romRefSchema>;
export const downloadRequestSchema = z.object({
  source: sourceSchema,
  gameUrl: z.string(),
  fileIndex: z.number().int().nonnegative(),
  title: z.string(),
  icon: text,
  filename: z.string(),
  size: text,
  consoleName: z.string().nullable().optional(),
  romCode: z.string().nullable().optional(),
});
export type DownloadRequest = z.infer<typeof downloadRequestSchema>;
export const antivirusStatusSchema = z.enum([
  'pending',
  'scanning',
  'clean',
  'infected',
  'quarantined',
  'accepted_risk',
  'inconclusive',
  'error',
]);
export type AntivirusStatus = z.infer<typeof antivirusStatusSchema>;

export const antivirusReportSchema = z.object({
  status: antivirusStatusSchema,
  threat_name: z.string().nullable().optional(),
  engine: z.string().optional(),
  engine_version: z.string().optional(),
  database_version: z.string().optional(),
  sha256: z.string().optional(),
  scan_duration_ms: z.number().nonnegative().optional(),
  scan_complete: z.boolean().optional(),
  scanned_at: z.string().nullable().optional(),
  quarantine_id: z.string().nullable().optional(),
  original_path: z.string().nullable().optional(),
  quarantined_path: z.string().nullable().optional(),
  error: z.string().nullable().optional(),
});
export type AntivirusReport = z.infer<typeof antivirusReportSchema>;

export const downloadStatusSchema = z.enum(['queued', 'downloading', 'paused', 'scanning', 'completed', 'cancelled', 'failed']);
export type DownloadStatus = z.infer<typeof downloadStatusSchema>;
export const downloadTaskSchema = downloadRequestSchema.extend({
  id: z.string(),
  status: downloadStatusSchema,
  receivedBytes: z.number().finite().nonnegative(),
  totalBytes: z.number().finite().nonnegative().nullable(),
  startedAt: z.string(),
  completedAt: z.string().nullable(),
  destination: z.string().nullable(),
  installDir: z.string().nullable().optional(),
  error: z.string().nullable(),
  platform: z.enum(['desktop', 'web']),
  speedBytesPerSec: z.number().finite().nonnegative().nullable().optional(),
  activeConnections: z.number().int().nonnegative().nullable().optional(),
  segmented: z.boolean().nullable().optional(),
  resumed: z.boolean().nullable().optional(),
  sha256: z.string().nullable().optional(),
  antivirus: antivirusReportSchema.nullable().optional(),
});
export type DownloadTask = z.infer<typeof downloadTaskSchema>;
export const gameSchema = z.object({
  name: text, console: z.string().nullable().optional(), description: text,
  ai_description: z.string().nullable().optional(),
  ai_model: z.string().nullable().optional(),
  accent_color: z.string().nullable().optional(),
  release_date: text, reviews_count: number,
  stars_rate: number, publisher: text, regions: z.array(z.string()).nullable(),
  icon: text, original_icon: z.string().nullable().optional(),
  screenshots: z.array(z.string()).nullable(), downloads: z.array(downloadSchema).nullable(),
  box_3d: z.string().nullable().optional(),
  background: z.string().nullable().optional(),
  clear_logo: z.string().nullable().optional(),
  developer: z.string().nullable().optional(),
  genres: z.array(z.string()).nullable().optional(),
  esrb: z.string().nullable().optional(),
  max_players: z.number().int().nonnegative().nullable().optional(),
  cooperative: z.boolean().nullable().optional(),
  launchbox_id: z.number().int().positive().nullable().optional(),
  metadata_source: z.string().nullable().optional(),
});
export type Game = z.infer<typeof gameSchema>;
export const gameResponseSchema = z.object({ source: sourceSchema, label: z.string(), game: gameSchema });
export type GameResponse = z.infer<typeof gameResponseSchema>;
export const launchboxGameResponseSchema = z.object({ found: z.boolean(), game: gameSchema.nullable() });
export type LaunchBoxGameResponse = z.infer<typeof launchboxGameResponseSchema>;
export const aiDescriptionResponseSchema = z.discriminatedUnion('available', [
  z.object({ available: z.literal(true), description: z.string().min(1), model: z.string() }),
  z.object({ available: z.literal(false), description: z.null(), model: z.string(), reason: z.string().optional() }),
]);
export type AiDescriptionResponse = z.infer<typeof aiDescriptionResponseSchema>;
export type CatalogItem = SearchResult & {
  source: Source;
  groupKey?: string;
  groupedVariants?: GroupedVariant[];
  canonicalQuery?: string;
  originalTitle?: string | null;
  originalIcon?: string | null;
  launchboxId?: number | null;
  starsRate?: number | null;
  reviewsCount?: number | null;
  metadataSource?: string | null;
  installedCode?: string | null;
  installDir?: string | null;
};

export const installedFileSchema = z.object({
  filename: z.string(),
  path: z.string(),
  size_bytes: z.number().nonnegative(),
  size_label: z.string().nullable().optional(),
  downloaded_at: z.string(),
});
export type InstalledFile = z.infer<typeof installedFileSchema>;

export const installedImageRefSchema = z.object({
  url: z.string(),
  cache_key: z.string(),
  cache_path: z.string().nullable().optional(),
  content_type: z.string().nullable().optional(),
});
export type InstalledImageRef = z.infer<typeof installedImageRefSchema>;

export const installedImagesSchema = z.object({
  icon: installedImageRefSchema.nullable().optional(),
  original_icon: installedImageRefSchema.nullable().optional(),
  box_3d: installedImageRefSchema.nullable().optional(),
  background: installedImageRefSchema.nullable().optional(),
  clear_logo: installedImageRefSchema.nullable().optional(),
  screenshots: z.array(installedImageRefSchema).optional(),
});
export type InstalledImages = z.infer<typeof installedImagesSchema>;

export const installedMetadataSchema = z.object({
  name: z.string().nullable().optional(),
  description: z.string().nullable().optional(),
  ai_description: z.string().nullable().optional(),
  ai_model: z.string().nullable().optional(),
  accent_color: z.string().nullable().optional(),
  release_date: z.string().nullable().optional(),
  reviews_count: z.number().int().nonnegative().nullable().optional(),
  stars_rate: z.number().finite().nonnegative().nullable().optional(),
  publisher: z.string().nullable().optional(),
  developer: z.string().nullable().optional(),
  genres: z.array(z.string()).nullable().optional(),
  esrb: z.string().nullable().optional(),
  max_players: z.number().int().nonnegative().nullable().optional(),
  cooperative: z.boolean().nullable().optional(),
  regions: z.array(z.string()).nullable().optional(),
  launchbox_id: z.number().int().positive().nullable().optional(),
  metadata_source: z.string().nullable().optional(),
  size: z.string().nullable().optional(),
  downloads: z.number().finite().nonnegative().nullable().optional(),
});
export type InstalledMetadata = z.infer<typeof installedMetadataSchema>;

export const installedGameManifestSchema = z.object({
  schema_version: z.number().int().positive(),
  code: z.string(),
  console: z.string(),
  source: sourceSchema,
  source_label: z.string().optional(),
  game_url: z.string().nullable().optional(),
  file_index: z.number().int().nonnegative(),
  title: z.string(),
  installed_at: z.string(),
  updated_at: z.string(),
  install_dir: z.string(),
  primary_file: z.string(),
  files: z.array(installedFileSchema),
  metadata: installedMetadataSchema,
  images: installedImagesSchema,
  antivirus: antivirusReportSchema.nullable().optional(),
  active_emulation_profile: z.string().optional(),
  emulation_engine: z.string().optional(),
});
export type InstalledGameManifest = z.infer<typeof installedGameManifestSchema>;

export const installedGamesResponseSchema = z.object({
  roms_dir: z.string(),
  games: z.array(installedGameManifestSchema),
});
export type InstalledGamesResponse = z.infer<typeof installedGamesResponseSchema>;

export const installPrepareResponseSchema = z.object({
  code: z.string(),
  console: z.string(),
  relative_dir: z.string(),
  install_dir: z.string(),
  filename: z.string(),
});
export type InstallPrepareResponse = z.infer<typeof installPrepareResponseSchema>;

export const consoleCatalogSchema = z.object({
  consoles: z.array(z.object({
    name: z.string(),
    image: z.string().nullable().optional(),
    correlative_names: z.array(z.string()),
    providers: z.array(z.object({
      name: sourceSchema,
      console_name: z.string(),
      consult: z.object({
        method: z.literal('GET'), url: z.string(), params: z.record(z.string(), z.string()),
        search: z.object({ param: z.string().min(1), url: z.string().optional(), paginated: z.boolean().optional() }).optional(),
        pagination: z.discriminatedUnion('mode', [
          z.object({ mode: z.literal('path'), url_template: z.string() }),
          z.object({ mode: z.literal('query'), page_param: z.string() }),
        ]),
      }),
    })),
  })),
});
export type ConsoleEntry = z.infer<typeof consoleCatalogSchema>['consoles'][number];
