import { create } from 'zustand';
import { createJSONStorage, persist } from 'zustand/middleware';
import { z } from 'zod';
import {
  gameSchema,
  isValidSource,
  searchResultSchema,
  sourceSchema,
  type CatalogItem,
  type Game,
  type ProviderDescriptor,
  type Source,
} from '../types/contracts';
import { mergeEnabledSources } from '../config/providers';
import { itemId } from '../lib/format';

const entrySchema = searchResultSchema.extend({
  source: sourceSchema, id: z.string(), addedAt: z.string(), favorite: z.boolean(), inLibrary: z.boolean(), game: gameSchema.optional(),
});
export type LibraryEntry = z.infer<typeof entrySchema>;

const handoffSchema = z.object({
  id: z.string(),
  title: z.string(),
  source: sourceSchema,
  filename: z.string().nullable(),
  size: z.string().nullable(),
  icon: z.string().nullable(),
  date: z.string(),
  gameUrl: z.string().nullable(),
});

function sanitizeSourceList(raw: unknown): Source[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const seen = new Set<Source>();
  const valid: Source[] = [];
  for (const item of raw) {
    if (isValidSource(item) && !seen.has(item)) {
      seen.add(item);
      valid.push(item);
    }
  }
  return valid;
}

function sanitizeArray<T>(raw: unknown, schema: z.ZodType<T>): T[] {
  if (!Array.isArray(raw)) return [];
  const out: T[] = [];
  for (const item of raw) {
    const parsed = schema.safeParse(item);
    if (parsed.success) out.push(parsed.data);
  }
  return out;
}

const preferencesSchema = z.object({
  theme: z.enum(['dark', 'light']).catch('dark').default('dark'),
  accent: z.enum(['brand', 'coral', 'blue', 'green']).catch('brand').default('brand'),
  cardSize: z.enum(['compact', 'comfortable']).catch('comfortable').default('comfortable'),
  density: z.enum(['compact', 'comfortable']).catch('comfortable').default('comfortable'),
  enabledSources: z.array(z.unknown()).transform((items) => sanitizeSourceList(items) ?? []).default([]),
  knownSources: z.array(z.unknown()).transform((items) => sanitizeSourceList(items) ?? []).optional(),
  view: z.enum(['grid', 'list']).catch('grid').default('grid'),
  exploreGrouping: z.enum(['grouped', 'by_provider']).catch('by_provider').default('by_provider'),
  hfApiKey: z.string().catch('').default(''),
  hfModel: z.string().catch('openai/gpt-oss-120b').default('openai/gpt-oss-120b'),
  captchaApiKey: z.string().catch('').default(''),
});
export type Preferences = z.infer<typeof preferencesSchema>;

const savedSchema = z.object({
  entries: z.array(z.unknown()).transform((items) => sanitizeArray(items, entrySchema)).default([]),
  recents: z.array(z.unknown()).transform((items) => items.filter((q): q is string => typeof q === 'string')).default([]),
  handoffs: z.array(z.unknown()).transform((items) => sanitizeArray(items, handoffSchema)).default([]),
  preferences: preferencesSchema.default(() => preferencesSchema.parse({})),
});

export type LibraryState = z.infer<typeof savedSchema> & {
  notice: string | null;
  sourceErrors: Partial<Record<Source, { message: string; date: string }>>;
  setNotice: (notice: string | null) => void;
  recordError: (source: Source, message: string) => void;
  clearError: (source: Source) => void;
  addRecent: (query: string) => void;
  clearRecents: () => void;
  setPreferences: (preferences: Partial<Preferences>) => void;
  reconcileProviders: (providers: readonly ProviderDescriptor[]) => void;
  save: (item: CatalogItem, game?: Game) => void;
  toggleFavorite: (item: CatalogItem, game?: Game) => void;
  remove: (id: string) => void;
};

function sameStringArray(a: readonly string[] | undefined, b: readonly string[] | undefined): boolean {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

export function hydrateLibraryState(saved: unknown, current: LibraryState): LibraryState {
  if (!saved || typeof saved !== 'object') return current;
  const parsed = savedSchema.safeParse(saved);
  if (!parsed.success) return current;

  const rawPrefs = 'preferences' in saved && saved.preferences && typeof saved.preferences === 'object'
    ? (saved.preferences as { enabledSources?: unknown; knownSources?: unknown })
    : {};

  // Non-destructive hydration: preserve all syntactically valid source IDs even if a dynamic
  // provider is not in the static fallback list or is temporarily absent. Preference
  // reconciliation only runs after `GET /api/providers` succeeds.
  const validSavedEnabled = sanitizeSourceList(rawPrefs.enabledSources) ?? parsed.data.preferences.enabledSources;
  const validSavedKnown = sanitizeSourceList(rawPrefs.knownSources);

  return {
    ...current,
    ...parsed.data,
    preferences: {
      ...parsed.data.preferences,
      enabledSources: validSavedEnabled,
      ...(validSavedKnown !== undefined ? { knownSources: validSavedKnown } : {}),
    },
  };
}

function entry(item: CatalogItem, game?: Game): LibraryEntry {
  return { ...item, id: itemId(item), addedAt: new Date().toISOString(), favorite: false, inLibrary: false, ...(game ? { game } : {}) };
}

export const useLibrary = create<LibraryState>()(persist((set) => ({
  ...savedSchema.parse({}), notice: null, sourceErrors: {},
  setNotice: (notice) => set({ notice }),
  recordError: (source, message) => set((s) => ({ sourceErrors: { ...s.sourceErrors, [source]: { message, date: new Date().toISOString() } } })),
  clearError: (source) => set((s) => { const errors = { ...s.sourceErrors }; delete errors[source]; return { sourceErrors: errors }; }),
  addRecent: (query) => set((s) => ({ recents: [query, ...s.recents.filter((q) => q.toLowerCase() !== query.toLowerCase())].slice(0, 8) })),
  clearRecents: () => set({ recents: [] }),
  setPreferences: (preferences) => set((s) => ({ preferences: { ...s.preferences, ...preferences } })),
  reconcileProviders: (providers) => set((s) => {
    const { enabledSources, knownSources } = mergeEnabledSources(
      s.preferences.enabledSources,
      s.preferences.knownSources,
      providers,
    );
    if (
      sameStringArray(enabledSources, s.preferences.enabledSources) &&
      sameStringArray(knownSources, s.preferences.knownSources)
    ) {
      return s;
    }
    return {
      preferences: {
        ...s.preferences,
        enabledSources,
        knownSources,
      },
    };
  }),
  save: (item, game) => set((s) => {
    const old = s.entries.find((e) => e.id === itemId(item));
    const updated = { ...entry(item), ...old, ...item, ...(game ? { game } : {}), inLibrary: true };
    return { entries: [updated, ...s.entries.filter((e) => e.id !== updated.id)], notice: 'Jogo salvo na biblioteca.' };
  }),
  toggleFavorite: (item, game) => set((s) => {
    const old = s.entries.find((e) => e.id === itemId(item));
    const updated = { ...entry(item), ...old, ...item, ...(game ? { game } : {}), favorite: !old?.favorite };
    const rest = s.entries.filter((e) => e.id !== updated.id);
    return { entries: updated.favorite || updated.inLibrary ? [updated, ...rest] : rest };
  }),
  remove: (id) => set((s) => ({ entries: s.entries.flatMap((e) => e.id !== id ? [e] : e.favorite ? [{ ...e, inLibrary: false }] : []), notice: 'Jogo removido da biblioteca.' })),
}), {
  name: 'retromancy-v1',
  version: 2,
  migrate: (persistedState, version) => {
    if (version < 2 && persistedState && typeof persistedState === 'object') {
      const state = persistedState as { preferences?: Record<string, unknown> };
      return {
        ...state,
        preferences: { ...(state.preferences ?? {}), accent: 'brand' },
      };
    }
    return persistedState;
  },
  storage: createJSONStorage(() => ({
    getItem: (key) => { try { return localStorage.getItem(key); } catch { return null; } },
    setItem: (key, value) => { try { localStorage.setItem(key, value); } catch { if (typeof window !== 'undefined') window.dispatchEvent(new Event('storage-unavailable')); } },
    removeItem: (key) => { try { localStorage.removeItem(key); } catch { /* In-memory state still works. */ } },
  })),
  partialize: ({ entries, recents, handoffs, preferences }) => ({ entries, recents, handoffs, preferences }),
  merge: hydrateLibraryState,
}));
