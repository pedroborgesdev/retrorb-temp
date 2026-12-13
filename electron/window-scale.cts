// @ts-nocheck -- Kept as syntax-valid JS so Vitest can exercise the CJS Electron module directly.
export const CONSOLE_REF_WIDTH = 1366;
export const CONSOLE_REF_HEIGHT = 820;
export const MIN_USER_SCALE = 0.75;
export const MAX_USER_SCALE = 1.5;
export const MIN_ZOOM_FACTOR = 0.75;
export const MAX_ZOOM_FACTOR = 2.75;

/**
 * @param {number} contentWidth
 * @param {number} contentHeight
 * @param {number} [scaleMultiplier]
 * @returns {number}
 */
export function computeConsoleZoomFactor(contentWidth, contentHeight, scaleMultiplier = 1) {
  if (!Number.isFinite(contentWidth) || !Number.isFinite(contentHeight) || contentWidth <= 0 || contentHeight <= 0) {
    return 1;
  }
  const base = Math.max(1.0, Math.min(contentWidth / CONSOLE_REF_WIDTH, contentHeight / CONSOLE_REF_HEIGHT));
  const factor = Number.isFinite(scaleMultiplier)
    ? Math.min(MAX_USER_SCALE, Math.max(MIN_USER_SCALE, scaleMultiplier))
    : 1;
  const clamped = Math.min(MAX_ZOOM_FACTOR, Math.max(MIN_ZOOM_FACTOR, base * factor));
  return Math.round(clamped * 100) / 100;
}
