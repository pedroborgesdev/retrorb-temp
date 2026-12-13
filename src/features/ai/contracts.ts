import { z } from 'zod';

export interface DescriptionMetadata {
  genres?: string[];
  developer?: string | null;
  publisher?: string | null;
  release_date?: string | null;
  players?: number | null;
  cooperative?: boolean | null;
  features?: string[];
}

export function descriptionMetadata(game?: {
  genres?: string[] | null; developer?: string | null; publisher?: string | null;
  release_date?: string | null; max_players?: number | null; cooperative?: boolean | null;
} | null): DescriptionMetadata {
  return {
    ...(game?.genres?.length ? { genres: game.genres } : {}),
    ...(game?.developer ? { developer: game.developer } : {}),
    ...(game?.publisher ? { publisher: game.publisher } : {}),
    ...(game?.release_date ? { release_date: game.release_date } : {}),
    ...(game?.max_players != null ? { players: game.max_players } : {}),
    ...(game?.cooperative != null ? { cooperative: game.cooperative } : {}),
  };
}

export const localAIStatusSchema = z.object({
  installed: z.boolean(), installing: z.boolean(), running: z.boolean(), paused: z.boolean(),
  progress: z.number(), stage: z.string(), error: z.string().optional(),
  model: z.string(), model_bytes: z.number(), runtime_version: z.string(),
  hardware: z.object({
    os: z.string(), arch: z.string(), cpus: z.number(), avx2: z.boolean(),
    total_memory_bytes: z.number(), available_memory_bytes: z.number(),
    compatible: z.boolean(), reason: z.string().optional(),
  }),
});
export type LocalAIStatus = z.infer<typeof localAIStatusSchema>;
