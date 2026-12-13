import { describe, expect, it } from 'vitest';
import { computeConsoleZoomFactor } from './window-scale.cts';

describe('computeConsoleZoomFactor', () => {
  it('keeps default 1366x850 window and smaller viewports at 1.0x', () => {
    expect(computeConsoleZoomFactor(1366, 850)).toBe(1);
    expect(computeConsoleZoomFactor(860, 600)).toBe(1);
  });

  it('scales proportionally across 1080p, 1440p, 4K and ultrawide resolutions', () => {
    expect(computeConsoleZoomFactor(1920, 1040)).toBe(1.27);
    expect(computeConsoleZoomFactor(1920, 1080)).toBe(1.32);
    expect(computeConsoleZoomFactor(2560, 1400)).toBe(1.71);
    expect(computeConsoleZoomFactor(2560, 1440)).toBe(1.76);
    expect(computeConsoleZoomFactor(3840, 2160)).toBe(2.63);
    expect(computeConsoleZoomFactor(2560, 1080)).toBe(1.32);
  });

  it('applies user scale multiplier cleanly and clamps bounds', () => {
    expect(computeConsoleZoomFactor(1366, 850, 0.85)).toBe(0.85);
    expect(computeConsoleZoomFactor(1366, 850, 1.2)).toBe(1.2);
    expect(computeConsoleZoomFactor(1920, 1080, 0.85)).toBe(1.12);
    expect(computeConsoleZoomFactor(1920, 1080, 1.2)).toBe(1.58);
    expect(computeConsoleZoomFactor(1366, 850, 0.2)).toBe(0.75);
    expect(computeConsoleZoomFactor(1366, 850, 3)).toBe(1.5);
    expect(computeConsoleZoomFactor(3840, 2160, 1.5)).toBe(2.75);
  });

  it('clamps extreme 8K viewports and rejects invalid inputs', () => {
    expect(computeConsoleZoomFactor(7680, 4320)).toBe(2.75);
    expect(computeConsoleZoomFactor(0, 800)).toBe(1);
    expect(computeConsoleZoomFactor(1366, -100)).toBe(1);
    expect(computeConsoleZoomFactor(Number.NaN, 1080)).toBe(1);
    expect(computeConsoleZoomFactor(1920, Number.POSITIVE_INFINITY)).toBe(1);
  });
});
