import { expect, test, type Page } from '@playwright/test';

const aiStatus = {
  installed: false, installing: false, running: false, paused: false, progress: 0, stage: 'idle',
  model: 'SmolLM2-360M-Instruct-Q4_K_M', model_bytes: 270590880, runtime_version: 'b13077',
  hardware: { os: 'linux', arch: 'amd64', cpus: 4, avx2: true, total_memory_bytes: 8 * 2 ** 30, available_memory_bytes: 4 * 2 ** 30, compatible: true },
};

async function desktopOnboarding(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('retrorb-v1', JSON.stringify({ version: 2, state: { preferences: { language: 'en', animationsEnabled: false, resourceSetupComplete: false } } }));
    Object.assign(window, { desktop: {
      windowAction() {},
      openExternal: async () => {},
      downloadList: async () => [],
      onDownloadChanged: () => () => {},
    } });
  });
}

async function chooseResources(page: Page) {
  // Open a secondary route to isolate onboarding from the Home's startup screen.
  await page.goto('/#/settings');
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
  await dialog.getByRole('checkbox', { name: 'I have read and agree to the terms and conditions.' }).check();
  await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(dialog.getByRole('heading', { name: 'Choose resources' })).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Continue', exact: true })).toBeEnabled();
  return dialog;
}

for (const optionalInstalled of [true, false]) {
  test(`skips downloads when LaunchBox is ready and optional resources are ${optionalInstalled ? 'installed' : 'not selected'}`, async ({ page }) => {
    await desktopOnboarding(page);
    let resourceRequests = 0;
    await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path.startsWith('/api/resources/') || path.startsWith('/api/metadata/launchbox/') || path.startsWith('/api/ai/local/')) resourceRequests++;
      const data = path === '/api/metadata/launchbox/stats' ? { ready: true }
        : path === '/api/resources/clamav' ? { installed: optionalInstalled, active: optionalInstalled, version: '1.5.5', database_version: 'daily', binary: '/clamav' }
        : path === '/api/resources/flaresolverr' ? { installed: optionalInstalled, version: 'test', binary: '/flaresolverr' }
        : path === '/api/ai/local/status' ? { ...aiStatus, installed: optionalInstalled }
        : path === '/api/providers' ? { providers: [] }
        : path === '/api/consoles' ? { consoles: [] }
        : path === '/api/library/installed' ? { games: [] }
        : path === '/api/health' ? { status: 'ok', game_running: false }
        : {};
      await route.fulfill({ json: data });
    });
    const dialog = await chooseResources(page);
    const ai = dialog.getByRole('checkbox', { name: /Local AI for descriptions/ });
    if (optionalInstalled) {
      await expect(ai).toBeDisabled();
      await expect(ai).toBeChecked();
      await expect(dialog.getByText('The local model is already installed. No download is needed.')).toBeVisible();
    } else {
      await expect(ai).toBeEnabled();
      await expect(ai).not.toBeChecked();
    }
    const requestsBeforeContinue = resourceRequests;
    await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
    await expect(dialog.getByRole('heading', { name: 'Everything is ready!' })).toBeVisible();
    expect(resourceRequests).toBe(requestsBeforeContinue);
  });
}

test('keeps the download step when an uninstalled AI is selected and waits until it finishes', async ({ page }) => {
  await desktopOnboarding(page);
  let installingAI = false;
  let completeAI = false;
  let installRequests = 0;
  await page.route(/^https?:\/\/[^/]+\/api\//, async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/api/ai/local/install') { installingAI = true; installRequests++; }
    const data = path === '/api/metadata/launchbox/stats' ? { ready: true }
      : path === '/api/resources/clamav' ? { installed: true, active: true, version: '1.5.5', database_version: 'daily', binary: '/clamav' }
      : path === '/api/resources/flaresolverr' ? { installed: true, version: 'test', binary: '/flaresolverr' }
      : path.startsWith('/api/ai/local/') ? { ...aiStatus, installed: completeAI, installing: installingAI && !completeAI, progress: completeAI ? 100 : 50 }
      : path === '/api/providers' ? { providers: [] }
      : path === '/api/consoles' ? { consoles: [] }
      : path === '/api/library/installed' ? { games: [] }
      : path === '/api/health' ? { status: 'ok', game_running: false }
      : {};
    await route.fulfill({ json: data });
  });
  const dialog = await chooseResources(page);
  await dialog.getByRole('checkbox', { name: /Local AI for descriptions/ }).check();
  await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(dialog.getByRole('heading', { name: 'Preparing your resources' })).toBeVisible();
  await expect(dialog.getByRole('progressbar')).toBeVisible();
  expect(installRequests).toBe(1);
  completeAI = true;
  await expect(dialog.getByRole('heading', { name: 'Everything is ready!' })).toBeVisible();
});
