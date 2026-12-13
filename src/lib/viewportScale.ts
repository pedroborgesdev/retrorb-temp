export const CONSOLE_REF_WIDTH = 1366;
export const CONSOLE_REF_HEIGHT = 820;
export const UI_SCALE_MIN = 0.75;
export const UI_SCALE_MAX = 1.5;
export const UI_SCALE_STEP = 0.05;
export const UI_SCALE_DEFAULT = 1.0;
export const MIN_ZOOM_FACTOR = 0.75;
export const MAX_ZOOM_FACTOR = 2.75;

let activeWebCssZoom = 1;

export function clampUiScale(value: number): number {
  if (!Number.isFinite(value)) return UI_SCALE_DEFAULT;
  const clamped = Math.min(UI_SCALE_MAX, Math.max(UI_SCALE_MIN, value));
  return Math.round(clamped * 100) / 100;
}

export function computeConsoleZoomFactor(width: number, height: number, scaleMultiplier = 1): number {
  if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) {
    return 1;
  }
  const base = Math.max(1.0, Math.min(width / CONSOLE_REF_WIDTH, height / CONSOLE_REF_HEIGHT));
  const factor = clampUiScale(scaleMultiplier);
  const clamped = Math.min(MAX_ZOOM_FACTOR, Math.max(MIN_ZOOM_FACTOR, base * factor));
  return Math.round(clamped * 100) / 100;
}

export function getCssZoomFactor(): number {
  return activeWebCssZoom;
}

export function applyWebViewportScale(scaleMultiplier = 1): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return () => {};
  }

  let resizeTimer: number | undefined;
  const sync = () => {
    const scale = computeConsoleZoomFactor(window.innerWidth, window.innerHeight, scaleMultiplier);
    activeWebCssZoom = scale;
    document.documentElement.style.zoom = scale !== 1 ? String(scale) : '';
    document.documentElement.style.setProperty('--retro-web-zoom', String(scale));
  };

  const onResize = () => {
    if (resizeTimer !== undefined) window.clearTimeout(resizeTimer);
    resizeTimer = window.setTimeout(() => {
      resizeTimer = undefined;
      sync();
    }, 40);
  };

  sync();
  window.addEventListener('resize', onResize);

  return () => {
    window.removeEventListener('resize', onResize);
    if (resizeTimer !== undefined) window.clearTimeout(resizeTimer);
    activeWebCssZoom = 1;
    document.documentElement.style.zoom = '';
    document.documentElement.style.removeProperty('--retro-web-zoom');
  };
}
