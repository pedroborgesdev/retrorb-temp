import { describe, expect, it } from 'vitest';
import {
  isLibraryPathname,
  resolveShellTransition,
  routeKeyFromLocation,
} from './routeTransition';

describe('routeTransition helpers', () => {
  it('identifies library routes', () => {
    expect(isLibraryPathname('/library')).toBe(true);
    expect(isLibraryPathname('/library/game/RO1-zelda01')).toBe(true);
    expect(isLibraryPathname('/library/game/RO1-zelda01%20dx')).toBe(true);
    expect(isLibraryPathname('/')).toBe(false);
    expect(isLibraryPathname('/explore')).toBe(false);
    expect(isLibraryPathname('/library-other')).toBe(false);
  });

  it('builds route keys preserving search only on /game', () => {
    expect(routeKeyFromLocation('/game', '?source=vimm&url=123')).toBe('/game?source=vimm&url=123');
    expect(routeKeyFromLocation('/explore', '?q=mario')).toBe('/explore');
    expect(routeKeyFromLocation('/library', '')).toBe('/library');
  });
});

describe('resolveShellTransition', () => {
  it('stays idle on non-library route without sidebar', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/explore',
        routeKey: '/explore',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'idle',
      routeChanged: false,
      displayedIsLibrary: false,
      targetIsLibrary: false,
      showSidebar: false,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: false,
    });
  });

  it('animates sidebar entrance before showing library outlet when sidebar has not entered yet', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library',
        sidebarDismissedForKey: null,
        sidebarEntered: false,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'sidebar-entering',
      routeChanged: false,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: true,
      sidebarExiting: false,
      showOutlet: false,
      outletExiting: false,
      freezeSidebarLocation: false,
    });
  });

  it('stays idle on library route with sidebar and outlet visible after entrance completes', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'idle',
      routeChanged: false,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: false,
    });
  });

  it('waits for non-library page exit before mounting the library sidebar', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/explore',
        routeKey: '/library',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'page-exiting',
      routeChanged: true,
      displayedIsLibrary: false,
      targetIsLibrary: true,
      showSidebar: false,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: true,
      freezeSidebarLocation: false,
    });
  });

  it('keeps the library sidebar mounted and live when navigating within the library', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library/game/RO1-zelda01',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'page-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: true,
      freezeSidebarLocation: false,
    });
  });

  it('stays in sidebar-entering without mounting outlet if another game is clicked mid-sidebar-enter', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library/game/RO1-zelda01',
        sidebarDismissedForKey: null,
        sidebarEntered: false,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'sidebar-entering',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: true,
      sidebarExiting: false,
      showOutlet: false,
      outletExiting: false,
      freezeSidebarLocation: false,
    });
  });

  it('exits the sidebar first and holds page transition when leaving the library on desktop', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library/game/RO1-zelda01',
        routeKey: '/explore',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'sidebar-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: false,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: true,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: true,
    });
  });

  it('exits the sidebar cleanly without flashing outlet if leaving mid-sidebar-enter', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/explore',
        sidebarDismissedForKey: null,
        sidebarEntered: false,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'sidebar-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: false,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: true,
      showOutlet: false,
      outletExiting: false,
      freezeSidebarLocation: true,
    });
  });

  it('starts page exit without sidebar after sidebar dismissal completes', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library/game/RO1-zelda01',
        routeKey: '/explore',
        sidebarDismissedForKey: '/library/game/RO1-zelda01',
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'page-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: false,
      showSidebar: false,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: true,
      freezeSidebarLocation: false,
    });
  });

  it('shows outlet immediately and skips sidebar wait on mobile or reduced-motion', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library',
        sidebarDismissedForKey: null,
        sidebarEntered: false,
        canAnimateSidebar: false,
      }),
    ).toEqual({
      phase: 'idle',
      routeChanged: false,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: false,
    });

    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/explore',
        sidebarDismissedForKey: null,
        sidebarEntered: false,
        canAnimateSidebar: false,
      }),
    ).toEqual({
      phase: 'page-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: false,
      showSidebar: false,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: true,
      freezeSidebarLocation: false,
    });
  });

  it('stays in sidebar-exiting if user switches to another non-library route mid-sidebar-exit', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/downloads',
        sidebarDismissedForKey: null,
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'sidebar-exiting',
      routeChanged: true,
      displayedIsLibrary: true,
      targetIsLibrary: false,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: true,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: true,
    });
  });

  it('returns cleanly to idle with sidebar visible if leaving library is cancelled back to the same route', () => {
    expect(
      resolveShellTransition({
        displayedKey: '/library',
        routeKey: '/library',
        sidebarDismissedForKey: '/library',
        sidebarEntered: true,
        canAnimateSidebar: true,
      }),
    ).toEqual({
      phase: 'idle',
      routeChanged: false,
      displayedIsLibrary: true,
      targetIsLibrary: true,
      showSidebar: true,
      sidebarEntering: false,
      sidebarExiting: false,
      showOutlet: true,
      outletExiting: false,
      freezeSidebarLocation: false,
    });
  });
});
