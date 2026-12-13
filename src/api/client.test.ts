import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { z } from 'zod';

const { logErrorMock, logInfoMock } = vi.hoisted(() => ({
  logErrorMock: vi.fn(),
  logInfoMock: vi.fn(),
}));

vi.mock('../lib/logger', () => ({
  logError: logErrorMock,
  logInfo: logInfoMock,
}));

import { ApiError, request, requestStream } from './client';

describe('API client request()', () => {
  beforeEach(() => {
    logErrorMock.mockReset();
    logInfoMock.mockReset();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('rethrows AbortError when response.json() rejects due to abort without logging invalid response', async () => {
    const controller = new AbortController();
    const abortErr = new DOMException('The operation was aborted.', 'AbortError');
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({
        ok: true,
        status: 200,
        json: async () => {
          controller.abort();
          throw abortErr;
        },
      })),
    );

    await expect(
      request('/library/installed/RO1-test', {}, z.object({ code: z.string() }), controller.signal),
    ).rejects.toMatchObject({ name: 'AbortError' });

    expect(logErrorMock).not.toHaveBeenCalled();
  });

  it('throws ApiError and logs Zod issue details when JSON schema validation genuinely fails', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({
        ok: true,
        status: 200,
        json: async () => ({ code: 123 }),
      })),
    );

    await expect(
      request('/library/installed/RO1-test', {}, z.object({ code: z.string() })),
    ).rejects.toEqual(new ApiError('The API returned data in an unexpected format.', 200));

    expect(logErrorMock).toHaveBeenCalledWith(
      'ui.api',
      'Invalid response on GET /library/installed/RO1-test',
      expect.objectContaining({
        method: 'GET',
        path: '/library/installed/RO1-test',
        status: 200,
        issue: expect.stringContaining('code:'),
      }),
    );
  });
});

describe('API client POST streams', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('sends JSON and forwards streamed progress events', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      expect(init?.method).toBe('POST');
      expect(init?.body).toBe(JSON.stringify({ force_download: true }));
      return new Response('event: progress\ndata: {"stage":"download","percent":45}\n\nevent: done\ndata: {"stage":"complete"}\n\n', {
        status: 200,
        headers: { 'Content-Type': 'text/event-stream' },
      });
    });
    vi.stubGlobal('fetch', fetchMock);
    const updates: Array<{ event: string; stage: string }> = [];

    const result = await requestStream(
      '/resources/example/stream',
      {},
      z.object({ stage: z.string(), percent: z.number().optional() }),
      (event, payload) => updates.push({ event, stage: payload.stage }),
      undefined,
      { method: 'POST', body: { force_download: true } },
    );

    expect(result.stage).toBe('complete');
    expect(updates).toEqual([{ event: 'progress', stage: 'download' }, { event: 'done', stage: 'complete' }]);
    expect(fetchMock).toHaveBeenCalledOnce();
  });
});
