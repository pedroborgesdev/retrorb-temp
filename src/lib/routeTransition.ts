export const PAGE_EXIT_MS = 160;
export const LIBRARY_SIDEBAR_ENTER_MS = 280;
export const LIBRARY_SIDEBAR_EXIT_MS = 220;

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

export function isLibraryPathname(pathname: string): boolean {
  return pathname === '/library' || pathname.startsWith('/library/game/');
}

export function routeKeyFromLocation(pathname: string, search: string): string {
  return pathname === '/game' ? `${pathname}${search}` : pathname;
}

export function canAnimateLibrarySidebar(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true;
  }
  return (
    window.matchMedia('(min-width: 768px)').matches &&
    !window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

export function resolveShellTransition({
  displayedKey,
  routeKey,
  sidebarDismissedForKey,
  sidebarEntered,
  canAnimateSidebar,
}: ShellTransitionInput): ShellTransitionState {
  const routeChanged = routeKey !== displayedKey;
  const displayedIsLibrary = isLibraryPathname(displayedKey.split('?')[0]);
  const targetIsLibrary = isLibraryPathname(routeKey.split('?')[0]);
  const leavingLibrary = routeChanged && displayedIsLibrary && !targetIsLibrary;
  const sidebarAlreadyDismissed = sidebarDismissedForKey === displayedKey;

  let phase: ShellTransitionPhase;
  if (leavingLibrary && canAnimateSidebar && !sidebarAlreadyDismissed) {
    phase = 'sidebar-exiting';
  } else if (displayedIsLibrary && targetIsLibrary && canAnimateSidebar && !sidebarEntered) {
    phase = 'sidebar-entering';
  } else if (routeChanged) {
    phase = 'page-exiting';
  } else {
    phase = 'idle';
  }

  const showSidebar =
    displayedIsLibrary &&
    (phase === 'idle' || phase === 'sidebar-entering' || phase === 'sidebar-exiting' || targetIsLibrary);
  const sidebarEntering = phase === 'sidebar-entering';
  const sidebarExiting = phase === 'sidebar-exiting';
  const showOutlet = !displayedIsLibrary || !canAnimateSidebar || sidebarEntered;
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
