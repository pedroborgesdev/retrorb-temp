import { expect, test } from '@playwright/test';

for (const animationsEnabled of [true, false]) {
  test(`startup waits for Home and exits with app animations ${animationsEnabled ? 'enabled' : 'disabled'}`, async ({ page }) => {
    // The application's animation setting is authoritative, including on systems
    // that advertise reduced motion (as with the other shell transitions).
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.addInitScript((enabled) => {
      localStorage.setItem('retrorb-v1', JSON.stringify({ version: 2, state: { preferences: { language: 'en', animationsEnabled: enabled } } }));
      const motion = { started: false, ended: false, middleOpacity: -1, contentTransform: '' };
      Object.assign(window, { startupMotion: motion });
      document.addEventListener('animationstart', (event) => {
        if (event.animationName !== 'retro-startup-exit') return;
        motion.started = true;
        const element = event.target as HTMLElement;
        setTimeout(() => {
          motion.middleOpacity = Number(getComputedStyle(element).opacity);
          motion.contentTransform = getComputedStyle(element.firstElementChild!).transform;
        }, 300);
      });
      document.addEventListener('animationend', (event) => {
        if (event.animationName === 'retro-startup-exit') motion.ended = true;
      }, true);
    }, animationsEnabled);

    let releaseConsoles!: () => void;
    const consolesGate = new Promise<void>((resolve) => { releaseConsoles = resolve; });
    await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path === '/api/consoles') await consolesGate;
      const data = path === '/api/consoles' ? { consoles: [] }
        : path === '/api/providers' ? { providers: [] }
        : path === '/api/library/installed' ? { games: [] }
        : path === '/api/health' ? { status: 'ok', game_running: false }
        : {};
      await route.fulfill({ json: data });
    });

    await page.goto('/');
    const splash = page.getByTestId('startup-screen');
    await expect(splash).toBeVisible();
    expect(await splash.evaluate((element) => getComputedStyle(element).animationName)).toBe('none');
    releaseConsoles();
    await expect(splash).toHaveCount(0, { timeout: 15_000 });
    const motion = await page.evaluate(() => (window as unknown as { startupMotion: { started: boolean; ended: boolean; middleOpacity: number; contentTransform: string } }).startupMotion);
    expect(motion.started).toBe(animationsEnabled);
    expect(motion.ended).toBe(animationsEnabled);
    if (animationsEnabled) {
      expect(motion.middleOpacity).toBeGreaterThan(0);
      expect(motion.middleOpacity).toBeLessThan(1);
      expect(motion.contentTransform).not.toBe('none');
    }
  });
}
