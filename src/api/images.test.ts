import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  clearImageBundleCacheForTests,
  imageBundleKey,
  normalizeThumbBucket,
  peekBundledImage,
  prefetchImageBundle,
  prefetchLaunchBoxMedia,
  scheduleHoverPrefetch,
  streamImageBundle,
} from './images';

describe('images batch client', () => {
  afterEach(() => {
    vi.useRealTimers();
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

  it('deduplicates concurrent in-flight keys across prefetchImageBundle and streamImageBundle', async () => {
    const encoder = new TextEncoder();
    const boxKey = imageBundleKey('https://images.launchbox-app.com/mario-box3d.png', 720);
    let enqueueResponse!: () => void;

    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        enqueueResponse = () => {
          controller.enqueue(
            encoder.encode(
              `${JSON.stringify({ id: boxKey, content_type: 'image/png', data: 'BAUG' })}\n`,
            ),
          );
          controller.close();
        };
      },
    });

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'application/x-ndjson' },
      }),
    );

    const prefetchPromise = prefetchImageBundle([
      { url: 'https://images.launchbox-app.com/mario-box3d.png', width: 720 },
    ]);

    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));

    const callerResolved = new Map<string, string | null>();
    const streamPromise = streamImageBundle(
      [{ url: 'https://images.launchbox-app.com/mario-box3d.png', width: 720 }],
      (key, dataUrl) => {
        callerResolved.set(key, dataUrl);
      },
    );

    enqueueResponse();
    await Promise.all([prefetchPromise, streamPromise]);

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(callerResolved.get(boxKey)).toBe('data:image/png;base64,BAUG');
  });

  it('prefetches LaunchBox media metadata, caches lookup, and warms bundleCache', async () => {
    const encoder = new TextEncoder();
    const boxUrl = 'https://images.launchbox-app.com/zelda-box3d.png';
    const logoUrl = 'https://images.launchbox-app.com/zelda-logo.png';
    const shotUrl = 'https://images.launchbox-app.com/zelda-shot.png';

    const boxKey = imageBundleKey(boxUrl, 720);
    const logoKey = imageBundleKey(logoUrl, 720);
    const shotKey = imageBundleKey(shotUrl, 720);

    const batchStream = new ReadableStream<Uint8Array>({
      start(controller) {
        for (const id of [boxKey, logoKey, shotKey]) {
          controller.enqueue(
            encoder.encode(
              `${JSON.stringify({ id, content_type: 'image/png', data: 'AQID' })}\n`,
            ),
          );
        }
        controller.close();
      },
    });

    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            found: true,
            launchbox_id: 777,
            box_3d: boxUrl,
            clear_logo: logoUrl,
            screenshots: [shotUrl],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(batchStream, {
          status: 200,
          headers: { 'Content-Type': 'application/x-ndjson' },
        }),
      );

    prefetchLaunchBoxMedia({
      launchboxId: 777,
      title: 'The Legend of Zelda: The Minish Cap',
      platform: 'Game Boy Advance',
    });

    await vi.waitFor(() => expect(peekBundledImage(boxUrl, 720)).toBe('data:image/png;base64,AQID'));
    expect(peekBundledImage(logoUrl, 720)).toBe('data:image/png;base64,AQID');
    expect(peekBundledImage(shotUrl, 720)).toBe('data:image/png;base64,AQID');
    expect(fetchSpy).toHaveBeenCalledTimes(2);
    expect(String(fetchSpy.mock.calls[0]?.[0])).toContain('/metadata/launchbox/media');
    const batchPayload = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body));
    expect(batchPayload.items.some((entry: { w: number }) => entry.w === 64)).toBe(false);

    // Repeat hint uses cached LaunchBox lookup and cached images without extra HTTP calls.
    prefetchLaunchBoxMedia({
      launchboxId: 777,
      title: 'The Legend of Zelda: The Minish Cap',
      platform: 'Game Boy Advance',
    });
    expect(fetchSpy).toHaveBeenCalledTimes(2);
  });

  it('cancels debounced hover prefetch when pointer leaves early', () => {
    vi.useFakeTimers();
    const task = vi.fn();
    const cancel = scheduleHoverPrefetch(task, 120);

    vi.advanceTimersByTime(80);
    cancel();
    vi.advanceTimersByTime(200);
    expect(task).not.toHaveBeenCalled();

    scheduleHoverPrefetch(task, 120);
    vi.advanceTimersByTime(120);
    expect(task).toHaveBeenCalledTimes(1);
  });
});
