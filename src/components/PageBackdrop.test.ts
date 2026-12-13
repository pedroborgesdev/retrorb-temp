import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  BACKDROP_RELEASE_GRACE_MS,
  getActivePageBackdrop,
  registerPageBackdrop,
  releasePageBackdrop,
  resetPageBackdropStoreForTests,
  type PageBackdropSpec,
} from './PageBackdrop';

function makeSpec(src: string): PageBackdropSpec {
  return {
    src,
    logicalKey: src,
    darkOpacity: 0.9,
    lightOpacity: 0.6,
    scrimClassName: 'bg-gradient-to-b from-canvas/45 via-canvas/10 to-canvas/75',
    showScrim: true,
    imgClassName: 'size-full object-cover object-center',
  };
}

afterEach(() => {
  vi.useRealTimers();
  resetPageBackdropStoreForTests();
});

describe('PageBackdrop store', () => {
  it('transitions directly from wallpaper A to wallpaper B within the release grace window without falling back to null', () => {
    vi.useFakeTimers();
    const ownerA = Symbol('home');
    const ownerB = Symbol('explore');

    registerPageBackdrop(ownerA, makeSpec('/assets/wallpapers/home.png'));
    expect(getActivePageBackdrop()?.src).toBe('/assets/wallpapers/home.png');

    releasePageBackdrop(ownerA);
    vi.advanceTimersByTime(BACKDROP_RELEASE_GRACE_MS - 30);
    // Wallpaper A stays active while page B is mounting.
    expect(getActivePageBackdrop()?.src).toBe('/assets/wallpapers/home.png');

    registerPageBackdrop(ownerB, makeSpec('/assets/wallpapers/explore.png'));
    vi.advanceTimersByTime(BACKDROP_RELEASE_GRACE_MS * 2);
    expect(getActivePageBackdrop()?.src).toBe('/assets/wallpapers/explore.png');
  });

  it('clears the active backdrop after the grace window when the next route has no wallpaper', () => {
    vi.useFakeTimers();
    const ownerA = Symbol('home');

    registerPageBackdrop(ownerA, makeSpec('/assets/wallpapers/home.png'));
    releasePageBackdrop(ownerA);

    vi.advanceTimersByTime(BACKDROP_RELEASE_GRACE_MS - 1);
    expect(getActivePageBackdrop()?.src).toBe('/assets/wallpapers/home.png');

    vi.advanceTimersByTime(1);
    expect(getActivePageBackdrop()).toBeNull();
  });

  it('clears the backdrop immediately when a mounted page passes null explicitly', () => {
    const ownerA = Symbol('game-details');

    registerPageBackdrop(ownerA, makeSpec('/assets/fanart.jpg'));
    expect(getActivePageBackdrop()?.src).toBe('/assets/fanart.jpg');

    registerPageBackdrop(ownerA, null);
    expect(getActivePageBackdrop()).toBeNull();
  });
});
