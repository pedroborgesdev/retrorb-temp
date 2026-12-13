import { z } from 'zod';
import { deleteJson, request } from './client';

export const LogEntrySchema = z.object({
  id: z.number(),
  ts: z.string(),
  level: z.enum(['INFO', 'ERROR']),
  source: z.string(),
  category: z.string().optional(),
  msg: z.string(),
  attrs: z.record(z.string(), z.unknown()).optional(),
});

export const LogsResponseSchema = z.object({
  entries: z.array(LogEntrySchema),
  total: z.number(),
  counts: z.object({
    info: z.number(),
    error: z.number(),
  }),
  log_file: z.string(),
  logs_dir: z.string(),
  file_size_bytes: z.number(),
});

const ClearLogsResponseSchema = z.object({
  status: z.string(),
});

export type LogEntry = z.infer<typeof LogEntrySchema>;
export type LogsResponse = z.infer<typeof LogsResponseSchema>;

export interface LogQueryParams {
  level?: 'ALL' | 'INFO' | 'ERROR';
  source?: 'all' | 'http' | 'api' | 'emulation' | 'ui';
  q?: string;
  limit?: number;
}

export const logsApi = {
  list(params: LogQueryParams = {}, signal?: AbortSignal): Promise<LogsResponse> {
    const query: Record<string, string> = {};
    if (params.level && params.level !== 'ALL') query.level = params.level;
    if (params.source && params.source !== 'all') query.source = params.source;
    if (params.q && params.q.trim()) query.q = params.q.trim();
    if (params.limit && params.limit > 0) query.limit = String(params.limit);
    return request('/logs', query, LogsResponseSchema, signal);
  },

  clear(): Promise<{ status: string }> {
    return deleteJson('/logs', ClearLogsResponseSchema);
  },
};
