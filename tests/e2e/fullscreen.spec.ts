import { expect, test, type Page } from '@playwright/test';

async function mockDesktop(page: Page, initiallyFullscreen = false, deferInitialReply = false) {
  await page.addInitScript(({ initiallyFullscreen, deferInitialReply }) => {
    localStorage.setItem('retrorb-v1', JSON.stringify({ version: 2, state: { preferences: { language: 'en', animationsEnabled: false, resourceSetupComplete: false } } }));
    const listeners = new Set<(value: boolean) => void>();
    Object.assign(window, {
      setTestFullscreen: (value: boolean) => listeners.forEach((listener) => listener(value)),
      desktop: {
        windowAction() {},
        isFullscreen: () => deferInitialReply
          ? new Promise<boolean>((resolve) => Object.assign(window, { resolveInitialFullscreen: resolve }))
          : Promise.resolve(initiallyFullscreen),
        onFullscreenChanged: (listener: (value: boolean) => void) => { listeners.add(listener); return () => listeners.delete(listener); },
        openExternal: async () => {}, downloadList: async () => [], onDownloadChanged: () => () => {},
      },
    });
  }, { initiallyFullscreen, deferInitialReply });
  await page.route(/^https?:\/\/[^/]+\/api\//, (route) => {
    const pathname = new URL(route.request().url()).pathname;
    const data = pathname === '/api/metadata/launchbox/stats' ? { ready: true }
      : pathname === '/api/resources/clamav' ? { installed: true, active: true, version: '1.5.5', database_version: 'daily', binary: '/clamav' }
      : pathname === '/api/resources/flaresolverr' ? { installed: true, version: 'test', binary: '/flaresolverr' }
      : pathname === '/api/ai/local/status' ? {
        installed: true, installing: false, running: false, paused: false, progress: 100, stage: 'ready',
        model: 'test', model_bytes: 1, runtime_version: 'test',
        hardware: { os: 'linux', arch: 'amd64', cpus: 4, avx2: true, total_memory_bytes: 8 * 2 ** 30, available_memory_bytes: 4 * 2 ** 30, compatible: true },
      }
      : pathname === '/api/providers' ? { providers: [] }
      : pathname === '/api/library/installed' ? { roms_dir: '/roms', games: [] }
      : pathname === '/api/consoles' ? { consoles: [] }
      : pathname === '/api/health' ? { status: 'ok', game_running: false }
      : {};
    return route.fulfill({ json: data });
  });
}

async function setFullscreen(page: Page, value: boolean) {
  await page.evaluate((value) => (window as unknown as { setTestFullscreen: (value: boolean) => void }).setTestFullscreen(value), value);
}

test('fullscreen hides the titlebar and removes reserved space from onboarding and modal backdrops', async ({ page }) => {
  await mockDesktop(page);
  await page.goto('/#/settings?tab=resources');
  const closeWindow = page.locator('button[aria-label="Close window"]');
  const onboarding = page.getByRole('dialog');
  const overlay = onboarding.locator('..');
  await expect(closeWindow).toBeVisible();
  await expect(overlay).toHaveCSS('top', '36px');
  await setFullscreen(page, true);
  await expect(closeWindow).toHaveCount(0);
  await expect(overlay).toHaveCSS('top', '0px');
  await setFullscreen(page, false);
  await expect(closeWindow).toBeVisible();
  await expect(overlay).toHaveCSS('top', '36px');

  await onboarding.getByRole('button', { name: 'Continue', exact: true }).click();
  await onboarding.getByRole('checkbox').check();
  await onboarding.getByRole('button', { name: 'Continue', exact: true }).click();
  await onboarding.getByRole('button', { name: 'Continue', exact: true }).click();
  await onboarding.getByRole('button', { name: 'Get started', exact: true }).click();
  await page.getByRole('button', { name: 'Remove', exact: true }).nth(1).click();
  const modal = page.locator('dialog[open]');
  await expect(modal).toBeVisible();
  expect(await modal.evaluate((element) => getComputedStyle(element, '::backdrop').top)).toBe('36px');
  await setFullscreen(page, true);
  await expect(closeWindow).toHaveCount(0);
  await expect(modal).not.toHaveClass(/retro-modal-desktop/);
  expect(await modal.evaluate((element) => getComputedStyle(element, '::backdrop').top)).toBe('0px');
  await setFullscreen(page, false);
  await expect(modal).toHaveClass(/retro-modal-desktop/);
  expect(await modal.evaluate((element) => getComputedStyle(element, '::backdrop').top)).toBe('36px');
});

test('reads the initial fullscreen state when opening the app', async ({ page }) => {
  await mockDesktop(page, true);
  await page.goto('/#/settings');
  await expect(page.getByRole('dialog')).toBeVisible();
  await expect(page.locator('button[aria-label="Close window"]')).toHaveCount(0);
  await expect(page.getByRole('dialog').locator('..')).toHaveCSS('top', '0px');
});

test('a delayed initial state cannot undo a newer fullscreen event', async ({ page }) => {
  await mockDesktop(page, false, true);
  await page.goto('/#/settings');
  await expect(page.getByRole('dialog')).toBeVisible();
  await setFullscreen(page, true);
  await expect(page.locator('button[aria-label="Close window"]')).toHaveCount(0);
  await page.evaluate(() => (window as unknown as { resolveInitialFullscreen: (value: boolean) => void }).resolveInitialFullscreen(false));
  await expect(page.getByRole('dialog').locator('..')).toHaveCSS('top', '0px');
  await expect(page.locator('button[aria-label="Close window"]')).toHaveCount(0);
});
