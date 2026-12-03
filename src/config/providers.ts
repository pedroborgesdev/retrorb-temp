import { z } from 'zod';
import romsfunLogo from '../assets/providers/romsfun.png';
import romspureLogo from '../assets/providers/romspure.png';
import romsgamesLogo from '../assets/providers/romsgames.png';
import wowromsLogo from '../assets/providers/wowroms.png';

export const SOURCE_PALETTES = ['coral', 'orange', 'teal', 'gold', 'blue', 'green'] as const;
export type SourcePalette = (typeof SOURCE_PALETTES)[number];
export const sourcePaletteSchema = z.enum(SOURCE_PALETTES);

export const SOURCE_TEXTURES = ['dots', 'grid'] as const;
export type SourceTexture = (typeof SOURCE_TEXTURES)[number];
export const sourceTextureSchema = z.enum(SOURCE_TEXTURES);

export const DEFAULT_SOURCE_PALETTE: SourcePalette = 'blue';
export const DEFAULT_SOURCE_TEXTURE: SourceTexture = 'dots';

export const SOURCE_ID_PATTERN = /^[a-z][a-z0-9_]{1,31}$/;
export const sourceSchema = z.string().regex(SOURCE_ID_PATTERN, 'Invalid source ID');
export type Source = string;

export function isValidSource(value: unknown): value is Source {
  return typeof value === 'string' && SOURCE_ID_PATTERN.test(value);
}

export interface ProviderThemeTokens {
  readonly bar: string;
  readonly border: string;
  readonly dot: string;
  readonly lume: string;
}

export const providerDescriptorSchema = z.object({
  id: sourceSchema,
  label: z.string().min(1).max(80),
  domain: z.string().min(1).max(255),
  palette: sourcePaletteSchema,
  texture: sourceTextureSchema,
  enabled_by_default: z.boolean().optional().default(true),
  captcha: z.object({
    required: z.boolean(),
    solver: z.string(),
    type: z.string(),
  }).optional(),
});
export type ProviderDescriptor = z.infer<typeof providerDescriptorSchema>;

export function isProviderOperational(provider: ProviderDescriptor, captchaApiKey: string): boolean {
  return provider.captcha?.required !== true || captchaApiKey.trim().length > 0;
}

export const providersResponseSchema = z.object({
  providers: z.array(providerDescriptorSchema),
  import_dir: z.string().optional(),
  source_files: z.record(z.string(), z.string()).optional(),
});
export type ProvidersResponse = z.infer<typeof providersResponseSchema>;

export const providerImportResponseSchema = z.object({
  imported: providerDescriptorSchema,
  source_file: z.string(),
  providers: z.array(providerDescriptorSchema),
  import_dir: z.string().optional(),
  source_files: z.record(z.string(), z.string()).optional(),
});
export type ProviderImportResponse = z.infer<typeof providerImportResponseSchema>;

export interface ProviderDefinition<Id extends string = string> {
  readonly id: Id;
  readonly label: string;
  readonly domain: string;
  readonly palette: SourcePalette;
  readonly texture: SourceTexture;
  readonly enabled_by_default?: boolean;
  readonly logo?: string;
}

/**
 * No built-in providers: every search provider is discovered dynamically from `/api/providers`
 * (populated from YAML manifests in the backend import folder).
 */
export const PROVIDER_DEFINITIONS = [] as const satisfies readonly ProviderDefinition[];

export const FALLBACK_PROVIDERS: readonly ProviderDescriptor[] = [];

export const sources: readonly Source[] = [];

export const PALETTE_THEME_MAP: Readonly<Record<SourcePalette, ProviderThemeTokens>> = {
  coral: { bar: 'bg-brand-coral', border: 'hover:border-brand-coral/55', dot: 'bg-brand-coral', lume: 'var(--retro-coral)' },
  orange: { bar: 'bg-brand-orange', border: 'hover:border-brand-orange/55', dot: 'bg-brand-orange', lume: 'var(--retro-orange)' },
  teal: { bar: 'bg-brand-teal', border: 'hover:border-brand-teal/55', dot: 'bg-brand-teal', lume: 'var(--retro-teal)' },
  gold: { bar: 'bg-brand-gold', border: 'hover:border-brand-gold/55', dot: 'bg-brand-gold', lume: 'var(--retro-gold)' },
  blue: { bar: 'bg-brand-blue', border: 'hover:border-brand-blue/55', dot: 'bg-brand-blue', lume: 'var(--retro-blue)' },
  green: { bar: 'bg-brand-green', border: 'hover:border-brand-green/55', dot: 'bg-brand-green', lume: 'var(--retro-green)' },
};

export const TEXTURE_MAP: Readonly<Record<SourceTexture, SourceTexture>> = {
  dots: 'dots',
  grid: 'grid',
};

export const sourceLabels: Record<Source, string> = {};

export const sourceDomains: Record<Source, string> = {};

export const sourcePalettes: Record<Source, SourcePalette> = {};

export const sourceTextures: Record<Source, SourceTexture> = {};

/** Optional bundled brand artwork matched by YAML provider ID. */
export const sourceLogos: Partial<Record<Source, string>> = {
  romsfun: romsfunLogo,
  romspure: romspureLogo,
  romsgames: romsgamesLogo,
  wowroms: wowromsLogo,
};

export const sourceThemeTokens: Record<Source, ProviderThemeTokens> = {};

export function resolvePalette(palette: string | undefined): SourcePalette {
  return palette && Object.prototype.hasOwnProperty.call(PALETTE_THEME_MAP, palette)
    ? (palette as SourcePalette)
    : DEFAULT_SOURCE_PALETTE;
}

export function resolveTexture(texture: string | undefined): SourceTexture {
  return texture && Object.prototype.hasOwnProperty.call(TEXTURE_MAP, texture)
    ? (texture as SourceTexture)
    : DEFAULT_SOURCE_TEXTURE;
}

export function getPaletteThemeTokens(palette: string | undefined): ProviderThemeTokens {
  return PALETTE_THEME_MAP[resolvePalette(palette)];
}

export function findProvider(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): ProviderDescriptor | undefined {
  return providers.find((p) => p.id === source);
}

export function formatFallbackSourceLabel(source: Source): string {
  return source
    .split('_')
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ') || source;
}

export function getSourceLabel(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): string {
  const match = findProvider(source, providers);
  if (match) return match.label;
  if (Object.prototype.hasOwnProperty.call(sourceLabels, source)) return sourceLabels[source];
  return formatFallbackSourceLabel(source);
}

export function getSourceDomain(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): string | undefined {
  const match = findProvider(source, providers);
  if (match) return match.domain;
  if (Object.prototype.hasOwnProperty.call(sourceDomains, source)) return sourceDomains[source];
  return undefined;
}

export function getSourcePalette(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): SourcePalette {
  const match = findProvider(source, providers);
  if (match) return resolvePalette(match.palette);
  if (Object.prototype.hasOwnProperty.call(sourcePalettes, source)) return resolvePalette(sourcePalettes[source]);
  return DEFAULT_SOURCE_PALETTE;
}

export function getSourceTexture(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): SourceTexture {
  const match = findProvider(source, providers);
  if (match) return resolveTexture(match.texture);
  if (Object.prototype.hasOwnProperty.call(sourceTextures, source)) return resolveTexture(sourceTextures[source]);
  return DEFAULT_SOURCE_TEXTURE;
}

export function getSourceThemeTokens(
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): ProviderThemeTokens {
  return getPaletteThemeTokens(getSourcePalette(source, providers));
}

export function getSourceLogo(source: Source): string | undefined {
  return Object.prototype.hasOwnProperty.call(sourceLogos, source) ? sourceLogos[source] : undefined;
}

const LEGACY_V2_SOURCES: readonly string[] = [];

export type MergeableProvider = Source | Pick<ProviderDescriptor, 'id' | 'enabled_by_default'>;

/**
 * Reconciles persisted enabled/known sources against discovered providers without destroying
 * saved user preferences for temporarily absent dynamic providers. Newly discovered providers
 * with `enabled_by_default !== false` are enabled automatically while respecting providers
 * the user explicitly disabled previously.
 */
export function mergeEnabledSources<S extends string>(
  enabled: readonly S[],
  known: readonly S[] | undefined,
  allSources: readonly (S | Pick<ProviderDescriptor, 'id' | 'enabled_by_default'>)[],
): { enabledSources: S[]; knownSources: S[] } {
  const baselineKnown = new Set<string>(known ?? LEGACY_V2_SOURCES);
  const mergedEnabled: S[] = [];
  for (const s of enabled) {
    if (isValidSource(s) && !mergedEnabled.includes(s)) {
      mergedEnabled.push(s);
    }
  }

  const mergedKnown: S[] = [];
  const pushKnown = (id: string) => {
    if (isValidSource(id) && !mergedKnown.includes(id as S)) {
      mergedKnown.push(id as S);
    }
  };

  for (const entry of allSources) {
    const id = typeof entry === 'string' ? entry : entry.id;
    const enabledByDefault = typeof entry === 'string' ? true : entry.enabled_by_default !== false;
    if (!isValidSource(id)) continue;
    pushKnown(id);
    if (!baselineKnown.has(id) && enabledByDefault && !mergedEnabled.includes(id as S)) {
      mergedEnabled.push(id as S);
    }
  }

  // Preserve previously known/enabled IDs even if a dynamic provider is temporarily absent.
  for (const id of mergedEnabled) {
    pushKnown(id);
  }
  if (known) {
    for (const id of known) {
      pushKnown(id);
    }
  }

  return {
    enabledSources: mergedEnabled,
    knownSources: mergedKnown,
  };
}

/** Validates whether an HTTPS URL belongs to the configured provider domain (including subdomains). */
export function matchesSourceDomain(
  rawUrl: string,
  source: Source,
  providers: readonly ProviderDescriptor[] = FALLBACK_PROVIDERS,
): boolean {
  try {
    const parsed = new URL(rawUrl);
    if (parsed.protocol !== 'https:') return false;
    const domain = getSourceDomain(source, providers);
    if (!domain) return false;
    const host = parsed.hostname.toLowerCase();
    const baseDomain = domain.toLowerCase().replace(/^www\./, '');
    return host === baseDomain || host.endsWith(`.${baseDomain}`);
  } catch {
    return false;
  }
}
