export function areAnimationsEnabled(flag?: boolean): boolean {
  if (flag === false) {
    return false;
  }
  if (typeof document !== 'undefined' && document.documentElement?.dataset?.animations === 'off') {
    return false;
  }
  return true;
}

export function shouldAnimate(flag?: boolean): boolean {
  if (!areAnimationsEnabled(flag)) {
    return false;
  }
  if (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  ) {
    return false;
  }
  return true;
}

export function syncAnimationsAttribute(enabled: boolean): void {
  if (typeof document === 'undefined') {
    return;
  }
  document.documentElement.dataset.animations = enabled ? 'on' : 'off';
}
