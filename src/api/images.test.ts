import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  clearImageBundleCacheForTests,
  imageBundleKey,
  normalizeThumbBucket,
  peekBundledImage,
  streamImageBundle,
} from './images';

describe('images batch client', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    clearImageBundleCacheForTests();
  });

  it('normalizes requested widths into server-matching cache buckets', () => {
    expect(normalizeThumbBucket(0)).toBe(0);
    expect(normalizeThumbBucket(64)).toBe(64);
    expect(normalizeThumbBucket(180)).toBe(160);
    expect(normalizeThumbBucket(360)).toBe(360);
    expect(normalizeThumbBucket(720)).toBe(720);
    expect(normalizeThumbBucket(1280)).toBe(1280);
  });

  it('streams NDJSON entries, caches valid data URLs, and isolates failed items', async () => {
    const encoder = new TextEncoder();
    const okKey = imageBundleKey('https://images.launchbox-app.com/box3d.png', 720);
    const badKey = imageBundleKey('https://images.launchbox-app.com/missing.jpg', 720);

    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(
          encoder.encode(
            `${JSON.stringify({ id: okKey, content_type: 'image/png', data: 'AQID' })}\n`,
          ),
        );
        controller.enqueue(
          encoder.encode(
            `${JSON.stringify({ id: badKey, error: 'Não foi possível carregar a imagem.' })}\n`,
          ),
        );
        controller.close();
      },
    });

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'application/x-ndjson' },
      }),
    );

    const resolved = new Map<string, string | null>();
    await streamImageBundle(
      [
        { url: 'https://images.launchbox-app.com/box3d.png', width: 720 },
        { url: 'https://images.launchbox-app.com/box3d.png', width: 700 },
        { url: 'https://images.launchbox-app.com/missing.jpg', width: 720 },
      ],
      (key, dataUrl) => {
        resolved.set(key, dataUrl);
      },
    );

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const [, init] = fetchSpy.mock.calls[0];
    const body = JSON.parse(String(init?.body));
    expect(body.items).toHaveLength(2);

    expect(resolved.get(okKey)).toBe('data:image/png;base64,AQID');
    expect(resolved.get(badKey)).toBeNull();
    expect(peekBundledImage('https://images.launchbox-app.com/box3d.png', 720)).toBe(
      'data:image/png;base64,AQID',
    );

    // Subsequent call on cached item resolves from memory without hitting fetch again.
    const cachedResolved = new Map<string, string | null>();
    await streamImageBundle(
      [{ url: 'https://images.launchbox-app.com/box3d.png', width: 720 }],
      (key, dataUrl) => {
        cachedResolved.set(key, dataUrl);
      },
    );
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(cachedResolved.get(okKey)).toBe('data:image/png;base64,AQID');
  });
});
