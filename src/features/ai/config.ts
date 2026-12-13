import { z } from 'zod';

export const DEFAULT_HF_MODEL = 'openai/gpt-oss-120b';
export const LOCAL_AI_MODEL = 'SmolLM2-360M-Instruct-Q4_K_M';
export const HF_MODEL_PRESETS = [DEFAULT_HF_MODEL, 'openai/gpt-oss-20b', 'meta-llama/Llama-3.3-70B-Instruct', 'Qwen/Qwen2.5-72B-Instruct'] as const;

// One preference boundary keeps this optional feature easy to remove.
export const aiPreferencesShape = {
  aiProvider: z.enum(['local', 'api']).catch('local').default('local'),
  aiAutoEnhance: z.boolean().catch(true).default(true),
  localAIThreads: z.number().int().min(1).max(8).catch(2).default(2),
  localAIIdleSeconds: z.number().int().min(5).max(300).catch(15).default(15),
  localAIPauseWhileGaming: z.boolean().catch(true).default(true),
  hfApiKey: z.string().catch('').default(''),
  hfModel: z.string().catch(DEFAULT_HF_MODEL).default(DEFAULT_HF_MODEL),
};
export type AIProvider = 'local' | 'api';
