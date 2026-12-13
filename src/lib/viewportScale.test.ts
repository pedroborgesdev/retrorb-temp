import { describe, expect, it } from 'vitest';
import { clampUiScale, computeConsoleZoomFactor, getCssZoomFactor } from './viewportScale';

describe('viewportScale', () => {
  it('computes console-style scale across common resolutions', () => {
    expect(computeConsoleZoomFactor(1366, 850)).toBe(1);
    expect(computeConsoleZoomFactor(860, 600)).toBe(1);
    expect(computeConsoleZoomFactor(1920, 1080)).toBe(1.32);
    expect(computeConsoleZoomFactor(2560, 1440)).toBe(1.76);
    expect(computeConsoleZoomFactor(3840, 2160)).toBe(2.63);
    expect(computeConsoleZoomFactor(7680, 4320)).toBe(2.75);
    expect(computeConsoleZoomFactor(0, 0)).toBe(1);
  });

  it('applies user scale multiplier and clamps uiScale bounds', () => {
    expect(computeConsoleZoomFactor(1366, 850, 0.85)).toBe(0.85);
    expect(computeConsoleZoomFactor(1366, 850, 1.2)).toBe(1.2);
    expect(computeConsoleZoomFactor(1920, 1080, 0.85)).toBe(1.12);
    expect(computeConsoleZoomFactor(1920, 1080, 1.2)).toBe(1.58);
    expect(computeConsoleZoomFactor(3840, 2160, 1.5)).toBe(2.75);
    expect(clampUiScale(0.5)).toBe(0.75);
    expect(clampUiScale(2)).toBe(1.5);
    expect(clampUiScale(1.1500001)).toBe(1.15);
    expect(clampUiScale(Number.NaN)).toBe(1);
  });

  it('defaults getCssZoomFactor to 1', () => {
    expect(getCssZoomFactor()).toBe(1);
  });
});
