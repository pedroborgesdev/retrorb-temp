import type { z } from 'zod';
import { useLibrary } from '../store/useLibrary';
import { tCore } from '../i18n/core';
import { logError, logInfo } from '../lib/logger';

function shouldLogApiPath(path: string): boolean {
  return path !== '/health' && path !== '/logs' && !path.startsWith('/logs/');
}

function nowMs(): number {
  return typeof performance !== 'undefined' ? performance.now() : Date.now();
}

async function readJsonBody(response: Response, signal?: AbortSignal | null): Promise<unknown> {
  try {
    return await response.json();
  } catch (error) {
    if (signal?.aborted || (error instanceof Error && error.name === 'AbortError')) {
      throw error instanceof Error ? error : new DOMException('Aborted', 'AbortError');
    }
    return null;
  }
}

function formatZodIssue(error: z.ZodError): string {
  const first = error.issues[0];
  if (!first) return error.message;
  const path = first.path.length > 0 ? `${first.path.join('.')}: ` : '';
  return `${path}${first.message}`;
}

export class ApiError extends Error {
  constructor(message: string, public readonly status = 0) { super(message); this.name = 'ApiError'; }
}

const protocol = typeof location === 'undefined' ? 'http:' : location.protocol;
const desktopPort = typeof window !== 'undefined' ? window.desktop?.apiPort : undefined;
const base = (import.meta.env.VITE_API_BASE_URL || (protocol === 'file:' ? `http://127.0.0.1:${desktopPort || import.meta.env.VITE_LOCAL_API_PORT || '5000'}/api` : '/api')).replace(/\/$/, '');

function localAPIHeaders(headers: HeadersInit = {}): Headers {
  const result = new Headers(headers);
  const captchaKey = useLibrary.getState().preferences.captchaApiKey.trim();
  if (captchaKey) result.set('X-Captcha-API-Key', captchaKey);
  return result;
}

export function apiUrl(path: string, params: Record<string, string> = {}): string {
  const qs = new URLSearchParams(params).toString();
  return qs ? `${base}${path}?${qs}` : `${base}${path}`;
}

/** The only HTTP boundary used by the renderer. Components never fetch. */
export async function request<T>(path: string, params: Record<string, string>, schema: z.ZodType<T>, signal?: AbortSignal): Promise<T> {
  const started = nowMs();
  let response: Response;
  try {
    response = await fetch(apiUrl(path, params), { signal, headers: localAPIHeaders({ Accept: 'application/json' }) });
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error;
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Network failure on GET ${path}`, { method: 'GET', path, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(tCore('api.networkError'));
  }
  const body: unknown = await readJsonBody(response, signal);
  if (!response.ok) {
    const message = body && typeof body === 'object' && 'error' in body && typeof body.error === 'string' ? body.error : tCore('api.httpError', { status: response.status });
    if (shouldLogApiPath(path)) {
      logError('ui.api', `GET ${path} -> ${response.status}: ${message}`, { method: 'GET', path, status: response.status, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(message, response.status);
  }
  const parsed = schema.safeParse(body);
  if (!parsed.success) {
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Invalid response on GET ${path}`, {
        method: 'GET',
        path,
        status: response.status,
        duration_ms: Math.round(nowMs() - started),
        issue: formatZodIssue(parsed.error),
      });
    }
    throw new ApiError(tCore('api.invalidFormat'), response.status);
  }
  return parsed.data;
}

/** Streams Server-Sent Events (with automatic JSON fallback) through the single renderer HTTP boundary. */
export async function requestStream<T, E extends string = string>(
  path: string,
  params: Record<string, string>,
  schema: z.ZodType<T>,
  onEvent?: (event: E, payload: T) => void,
  signal?: AbortSignal,
  options: { method?: 'GET' | 'POST'; body?: unknown } = {},
): Promise<T> {
  const started = nowMs();
  const method = options.method ?? 'GET';
  const headers: Record<string, string> = { Accept: 'text/event-stream, application/json' };
  if (method === 'POST') headers['Content-Type'] = 'application/json';
  let response: Response;
  try {
    response = await fetch(apiUrl(path, params), {
      method,
      signal,
      headers: localAPIHeaders(headers),
      ...(method === 'POST' ? { body: JSON.stringify(options.body ?? {}) } : {}),
    });
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error;
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Network failure on stream ${method} ${path}`, { method, path, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(tCore('api.networkError'));
  }

  const contentType = response.headers.get('content-type') || '';
  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);
    const message =
      body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
        ? body.error
        : tCore('api.httpError', { status: response.status });
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Stream ${method} ${path} -> ${response.status}: ${message}`, { method, path, status: response.status, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(message, response.status);
  }

  if (!contentType.includes('text/event-stream') || !response.body) {
    const body: unknown = await response.json().catch(() => null);
    const parsed = schema.safeParse(body);
    if (!parsed.success) throw new ApiError(tCore('api.invalidFormat'), response.status);
    onEvent?.('done' as E, parsed.data);
    return parsed.data;
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let buffer = '';
  let latest: T | null = null;

  const processFrame = (rawFrame: string) => {
    const frame = rawFrame.trim();
    if (!frame) return;
    let eventName = 'message';
    const dataLines: string[] = [];
    for (const line of frame.split('\n')) {
      if (!line || line.startsWith(':')) continue;
      if (line.startsWith('event:')) {
        eventName = line.slice(6).trim();
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart());
      }
    }
    if (!dataLines.length) return;
    const rawData = dataLines.join('\n');
    let parsedJson: unknown;
    try {
      parsedJson = JSON.parse(rawData);
    } catch {
      return;
    }

    if (eventName === 'error') {
      const message =
        parsedJson && typeof parsedJson === 'object' && 'error' in parsedJson && typeof parsedJson.error === 'string'
          ? parsedJson.error
          : tCore('api.gameLoadFailed');
      throw new ApiError(message, response.status);
    }

    const parsed = schema.safeParse(parsedJson);
    if (!parsed.success) return;
    latest = parsed.data;
    onEvent?.(eventName as E, parsed.data);
  };

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');
      let boundary = buffer.indexOf('\n\n');
      while (boundary !== -1) {
        const frame = buffer.slice(0, boundary);
        buffer = buffer.slice(boundary + 2);
        processFrame(frame);
        boundary = buffer.indexOf('\n\n');
      }
    }
    buffer += decoder.decode().replace(/\r\n/g, '\n');
    if (buffer.trim()) {
      processFrame(buffer);
    }
  } finally {
    reader.releaseLock();
  }

  if (latest === null) {
    throw new ApiError(tCore('api.invalidFormat'), response.status);
  }
  return latest;
}

async function executeJsonRequest<T>(
  path: string,
  init: RequestInit,
  schema: z.ZodType<T>,
): Promise<T> {
  const started = nowMs();
  const method = String(init.method || 'GET').toUpperCase();
  let response: Response;
  try {
    response = await fetch(`${base}${path}`, { ...init, headers: localAPIHeaders(init.headers) });
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error;
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Network failure on ${method} ${path}`, { method, path, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(tCore('api.networkError'));
  }
  const body: unknown = await readJsonBody(response, init.signal);
  if (!response.ok) {
    const message =
      body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
        ? body.error
        : tCore('api.httpError', { status: response.status });
    if (shouldLogApiPath(path)) {
      logError('ui.api', `${method} ${path} -> ${response.status}: ${message}`, { method, path, status: response.status, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(message, response.status);
  }
  const parsed = schema.safeParse(body);
  if (!parsed.success) {
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Invalid response on ${method} ${path}`, {
        method,
        path,
        status: response.status,
        duration_ms: Math.round(nowMs() - started),
        issue: formatZodIssue(parsed.error),
      });
    }
    throw new ApiError(tCore('api.invalidFormat'), response.status);
  }
  if (shouldLogApiPath(path) && method !== 'GET') {
    logInfo('ui.api', `${method} ${path} -> ${response.status}`, { method, path, status: response.status, duration_ms: Math.round(nowMs() - started) });
  }
  return parsed.data;
}

export function postJson<T>(
  path: string,
  payload: unknown,
  schema: z.ZodType<T>,
  options: { signal?: AbortSignal; headers?: Record<string, string> } = {},
): Promise<T> {
  return executeJsonRequest(
    path,
    {
      method: 'POST',
      signal: options.signal,
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        ...options.headers,
      },
      body: JSON.stringify(payload),
    },
    schema,
  );
}

export function putJson<T>(
  path: string,
  payload: unknown,
  schema: z.ZodType<T>,
  options: { signal?: AbortSignal; headers?: Record<string, string> } = {},
): Promise<T> {
  return executeJsonRequest(
    path,
    {
      method: 'PUT',
      signal: options.signal,
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        ...options.headers,
      },
      body: JSON.stringify(payload),
    },
    schema,
  );
}

export function postFormData<T>(
  path: string,
  formData: FormData,
  schema: z.ZodType<T>,
  signal?: AbortSignal,
): Promise<T> {
  return executeJsonRequest(
    path,
    {
      method: 'POST',
      signal,
      headers: { Accept: 'application/json' },
      body: formData,
    },
    schema,
  );
}

export function deleteJson<T>(
  path: string,
  schema: z.ZodType<T>,
  signal?: AbortSignal,
): Promise<T> {
  return executeJsonRequest(
    path,
    {
      method: 'DELETE',
      signal,
      headers: { Accept: 'application/json' },
    },
    schema,
  );
}

/** Streams newline-delimited JSON objects from a POST endpoint line by line. */
export async function postNdjsonStream<T>(
  path: string,
  payload: unknown,
  onItem: (item: T) => void,
  signal?: AbortSignal,
): Promise<void> {
  const started = nowMs();
  let response: Response;
  try {
    response = await fetch(`${base}${path}`, {
      method: 'POST',
      signal,
      headers: localAPIHeaders({
        Accept: 'application/x-ndjson',
        'Content-Type': 'application/json',
      }),
      body: JSON.stringify(payload),
    });
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error;
    if (shouldLogApiPath(path)) {
      logError('ui.api', `Network failure on POST ${path}`, { method: 'POST', path, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(tCore('api.networkError'));
  }

  if (!response.ok) {
    const body: unknown = await response.json().catch(() => null);
    const message =
      body && typeof body === 'object' && 'error' in body && typeof body.error === 'string'
        ? body.error
        : tCore('api.httpError', { status: response.status });
    if (shouldLogApiPath(path)) {
      logError('ui.api', `POST ${path} -> ${response.status}: ${message}`, { method: 'POST', path, status: response.status, duration_ms: Math.round(nowMs() - started) });
    }
    throw new ApiError(message, response.status);
  }

  if (!response.body) {
    const rawText = await response.text();
    for (const line of rawText.split('\n')) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      try {
        onItem(JSON.parse(trimmed) as T);
      } catch {
        // Ignore malformed lines
      }
    }
    return;
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let buffer = '';

  const flushLine = (rawLine: string) => {
    const trimmed = rawLine.trim();
    if (!trimmed) return;
    try {
      onItem(JSON.parse(trimmed) as T);
    } catch {
      // Ignore malformed lines
    }
  };

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let newlineIdx = buffer.indexOf('\n');
      while (newlineIdx !== -1) {
        const line = buffer.slice(0, newlineIdx);
        buffer = buffer.slice(newlineIdx + 1);
        flushLine(line);
        newlineIdx = buffer.indexOf('\n');
      }
    }
    buffer += decoder.decode();
    if (buffer.trim()) {
      flushLine(buffer);
    }
  } finally {
    reader.releaseLock();
  }
}
