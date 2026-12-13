import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react';
import { shouldAnimate } from '../lib/animations';
import { useLibrary } from '../store/useLibrary';

const useIsomorphicLayoutEffect = typeof window !== 'undefined' ? useLayoutEffect : useEffect;

interface RelativeRect {
  readonly left: number;
  readonly top: number;
}

function measureContainerRelativeRects(
  container: HTMLElement,
): { rects: Map<string, RelativeRect>; elements: Map<string, HTMLElement> } {
  const containerRect = container.getBoundingClientRect();
  const rects = new Map<string, RelativeRect>();
  const elements = new Map<string, HTMLElement>();

  const nodes = container.querySelectorAll<HTMLElement>('[data-flip-key]');
  for (const el of nodes) {
    const key = el.dataset.flipKey;
    if (!key) continue;
    if (el.offsetParent === container) {
      rects.set(key, {
        left: el.offsetLeft,
        top: el.offsetTop,
      });
    } else {
      const rect = el.getBoundingClientRect();
      rects.set(key, {
        left: rect.left - containerRect.left,
        top: rect.top - containerRect.top,
      });
    }
    elements.set(key, el);
  }

  return { rects, elements };
}

function cancelAllAnimations(activeAnims: Map<string, Animation>) {
  for (const anim of activeAnims.values()) {
    anim.cancel();
  }
  activeAnims.clear();
}

/**
 * Scroll-invariant FLIP layout gliding for existing cards using Web Animations API.
 * Safe under `<React.StrictMode>` double-effect mounts (entrances are driven via CSS `.retro-rise`,
 * and `ResizeObserver` only resets cached positions when container width changes).
 */
export function useFlipList(
  containerRef: RefObject<HTMLElement | null>,
  orderedKeys: readonly string[],
  options: { enabled: boolean; resetKey: string },
) {
  const { enabled, resetKey } = options;
  const animationsEnabled = useLibrary((s) => s.preferences.animationsEnabled);
  const keysSignature = orderedKeys.join('\u0000');

  const prevRectsRef = useRef<Map<string, RelativeRect>>(new Map());
  const activeAnimsRef = useRef<Map<string, Animation>>(new Map());
  const lastResetKeyRef = useRef<string>(resetKey);
  const lastWidthRef = useRef<number>(-1);

  useEffect(() => {
    const container = containerRef.current;
    if (!enabled || !shouldAnimate(animationsEnabled) || !container || typeof ResizeObserver === 'undefined') return;

    lastWidthRef.current = container.getBoundingClientRect().width;
    const observer = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (!entry || !containerRef.current) return;
      const nextWidth = entry.contentRect.width;
      if (Math.abs(nextWidth - lastWidthRef.current) <= 1) {
        return;
      }
      lastWidthRef.current = nextWidth;
      const { rects } = measureContainerRelativeRects(containerRef.current);
      prevRectsRef.current = rects;
    });
    observer.observe(container);
    return () => observer.disconnect();
  }, [containerRef, enabled, animationsEnabled, resetKey]);

  useIsomorphicLayoutEffect(() => {
    const container = containerRef.current;
    if (!enabled || !container) {
      cancelAllAnimations(activeAnimsRef.current);
      return;
    }

    if (lastResetKeyRef.current !== resetKey) {
      cancelAllAnimations(activeAnimsRef.current);
      prevRectsRef.current.clear();
      lastResetKeyRef.current = resetKey;
    }

    const animateAllowed = shouldAnimate(animationsEnabled);
    if (!animateAllowed) {
      cancelAllAnimations(activeAnimsRef.current);
    }

    const { rects: nextRects, elements: elementsByKey } = measureContainerRelativeRects(container);

    if (animateAllowed) {
      for (const [key, el] of elementsByKey) {
        const prev = prevRectsRef.current.get(key);
        const next = nextRects.get(key);
        if (!prev || !next) continue;

        const dx = prev.left - next.left;
        const dy = prev.top - next.top;
        if ((Math.abs(dx) > 1 || Math.abs(dy) > 1) && typeof el.animate === 'function') {
          activeAnimsRef.current.get(key)?.cancel();
          const anim = el.animate(
            [
              { transform: `translate3d(${dx}px, ${dy}px, 0)` },
              { transform: 'translate3d(0, 0, 0)' },
            ],
            {
              duration: 360,
              easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
            },
          );
          activeAnimsRef.current.set(key, anim);
          const cleanup = () => {
            if (activeAnimsRef.current.get(key) === anim) {
              activeAnimsRef.current.delete(key);
            }
          };
          anim.onfinish = cleanup;
          anim.oncancel = cleanup;
        }
      }
    }

    prevRectsRef.current = nextRects;
  }, [containerRef, enabled, animationsEnabled, resetKey, keysSignature]);
}
