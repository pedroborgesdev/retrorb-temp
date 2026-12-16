import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  imageBundleKey,
  MAX_IMAGE_BUNDLE_ITEMS,
  normalizeThumbBucket,
  peekBundledImage,
  streamImageBundle,
  type ImageBundleEntry,
  type ImageBundleRequest,
} from '../api/images';
import { safeUrl } from '../lib/format';

export function useImageBundle(requests: ImageBundleRequest[]): {
  get: (url: string | null | undefined, width: number) => ImageBundleEntry;
} {
  const [resolved, setResolved] = useState<Record<string, string>>({});
  const [failed, setFailed] = useState<Record<string, true>>({});

  const rawSignature = requests
    .map((req) => `${req.url}|${normalizeThumbBucket(req.width)}`)
    .join('\n');

  const uniqueRequests = useMemo(() => {
    const deduped: Array<{ key: string; url: string; width: number }> = [];
    const seen = new Set<string>();
    for (const req of requests) {
      const safe = safeUrl(req.url);
      if (!safe) continue;
      const bucket = normalizeThumbBucket(req.width);
      const key = imageBundleKey(safe, bucket);
      if (seen.has(key)) continue;
      seen.add(key);
      deduped.push({ key, url: safe, width: bucket });
      if (deduped.length >= MAX_IMAGE_BUNDLE_ITEMS) break;
    }
    return deduped;

    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rawSignature]);

  const uncachedRequests = useMemo(
    () => uniqueRequests.filter((item) => !peekBundledImage(item.url, item.width)),
    [uniqueRequests],
  );
  const requestsKey = uncachedRequests.map((item) => item.key).join('\n');

  useEffect(() => {
    const activeKeys = new Set(uniqueRequests.map((item) => item.key));
    setResolved((prev) => {
      let changed = false;
      const next: Record<string, string> = {};
      for (const key of Object.keys(prev)) {
        if (activeKeys.has(key)) next[key] = prev[key];
        else changed = true;
      }
      return changed ? next : prev;
    });
    setFailed((prev) => {
      let changed = false;
      const next: Record<string, true> = {};
      for (const key of Object.keys(prev)) {
        if (activeKeys.has(key)) next[key] = prev[key];
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [uniqueRequests]);

  const queuedKeySet = useMemo(() => {
    const set = new Set<string>();
    for (const item of uncachedRequests) {
      set.add(item.key);
    }
    return set;
  }, [uncachedRequests]);

  useEffect(() => {
    if (!requestsKey) return;
    const targets = requestsKey.split('\n').map((key) => {
      const sep = key.lastIndexOf('|w=');
      const url = sep > 0 ? key.slice(0, sep) : key;
      const width = sep > 0 ? Number.parseInt(key.slice(sep + 3), 10) : 0;
      return { url, width };
    });

    const controller = new AbortController();
    void streamImageBundle(
      targets,
      (key, dataUrl) => {
        if (controller.signal.aborted) return;
        if (dataUrl) {
          setResolved((prev) => (prev[key] === dataUrl ? prev : { ...prev, [key]: dataUrl }));
        } else {
          setFailed((prev) => (prev[key] ? prev : { ...prev, [key]: true }));
        }
      },
      controller.signal,
    ).catch(() => {
      if (controller.signal.aborted) return;
      setFailed((prev) => {
        let changed = false;
        const next = { ...prev };
        for (const item of uncachedRequests) {
          if (!peekBundledImage(item.url, item.width) && !next[item.key]) {
            next[item.key] = true;
            changed = true;
          }
        }
        return changed ? next : prev;
      });
    });

    return () => controller.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestsKey]);

  const get = useCallback(
    (url: string | null | undefined, width: number): ImageBundleEntry => {
      const safe = safeUrl(url);
      if (!safe) return { src: null, pending: false, failed: false };
      const key = imageBundleKey(safe, width);
      const src = peekBundledImage(safe, width) ?? resolved[key] ?? null;
      if (src) return { src, pending: false, failed: false };
      if (failed[key]) return { src: null, pending: false, failed: true };
      if (queuedKeySet.has(key)) return { src: null, pending: true, failed: false };
      return { src: null, pending: false, failed: false };
    },
    [resolved, failed, queuedKeySet],
  );

  return { get };
}
