import { areAnimationsEnabled } from './animations';

export const PAGE_EXIT_MS = 160;
export const LIBRARY_SIDEBAR_ENTER_MS = 280;
export const LIBRARY_SIDEBAR_EXIT_MS = 240;

export type ShellTransitionPhase =
  | 'idle'
  | 'sidebar-entering'
  | 'sidebar-exiting'
  | 'page-exiting';

export interface ShellTransitionInput {
  displayedKey: string;
  routeKey: string;
  sidebarDismissedForKey: string | null;
  sidebarEntered: boolean;
  canAnimateSidebar: boolean;
}

export interface ShellTransitionState {
  phase: ShellTransitionPhase;
  routeChanged: boolean;
  displayedIsLibrary: boolean;
  targetIsLibrary: boolean;
  showSidebar: boolean;
  sidebarEntering: boolean;
  sidebarExiting: boolean;
  showOutlet: boolean;
  outletExiting: boolean;
  freezeSidebarLocation: boolean;
}

export type SecondarySidebarKind = 'library' | 'retroarch' | null;

export function isLibraryPathname(pathname: string): boolean {
  return pathname === '/library' || pathname.startsWith('/library/game/');
}

export function isRetroArchPathname(pathname: string): boolean {
  return pathname === '/retroarch';
}

export function secondarySidebarKind(pathname: string): SecondarySidebarKind {
  if (isLibraryPathname(pathname)) return 'library';
  if (isRetroArchPathname(pathname)) return 'retroarch';
  return null;
}

export function routeKeyFromLocation(pathname: string, search: string): string {
  return pathname === '/game' ? `${pathname}${search}` : pathname;
}

export function canAnimateLibrarySidebar(animationsEnabled?: boolean): boolean {
  if (!areAnimationsEnabled(animationsEnabled)) {
    return false;
  }
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true;
  }
  return window.matchMedia('(min-width: 768px)').matches;
}

export function resolveShellTransition({
  displayedKey,
  routeKey,
  sidebarDismissedForKey,
  sidebarEntered,
  canAnimateSidebar,
}: ShellTransitionInput): ShellTransitionState {
  const routeChanged = routeKey !== displayedKey;
  const displayedPath = displayedKey.split('?')[0];
  const targetPath = routeKey.split('?')[0];
  const displayedIsLibrary = isLibraryPathname(displayedPath);
  const targetIsLibrary = isLibraryPathname(targetPath);
  const displayedKind = secondarySidebarKind(displayedPath);
  const targetKind = secondarySidebarKind(targetPath);
  const displayedHasSidebar = displayedKind !== null;
  const sameSidebar = displayedHasSidebar && displayedKind === targetKind;
  const leavingSidebar = routeChanged && displayedHasSidebar && !sameSidebar;
  const sidebarAlreadyDismissed = sidebarDismissedForKey === displayedKey;

  let phase: ShellTransitionPhase;
  if (leavingSidebar && canAnimateSidebar && !sidebarAlreadyDismissed) {
    phase = 'sidebar-exiting';
  } else if (displayedHasSidebar && (!routeChanged || sameSidebar) && canAnimateSidebar && !sidebarEntered) {
    phase = 'sidebar-entering';
  } else if (routeChanged) {
    phase = 'page-exiting';
  } else {
    phase = 'idle';
  }

  const showSidebar =
    displayedHasSidebar &&
    (phase === 'idle' || phase === 'sidebar-entering' || phase === 'sidebar-exiting' || sameSidebar);
  const sidebarEntering = phase === 'sidebar-entering';
  const sidebarExiting = phase === 'sidebar-exiting';
  const showOutlet = !displayedHasSidebar || !canAnimateSidebar || sidebarEntered;
  const outletExiting = phase === 'page-exiting' && showOutlet;

  return {
    phase,
    routeChanged,
    displayedIsLibrary,
    targetIsLibrary,
    showSidebar,
    sidebarEntering,
    sidebarExiting,
    showOutlet,
    outletExiting,
    freezeSidebarLocation: sidebarExiting,
  };
}
