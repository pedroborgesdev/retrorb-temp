import { test, expect } from '@playwright/test';

const model = 'SmolLM2-360M-Instruct-Q4_K_M';
const localStatus = {
  installed: true, installing: false, running: false, paused: false, progress: 100, stage: 'ready',
  model, model_bytes: 270590880, runtime_version: 'b13077',
  hardware: { os: 'linux', arch: 'amd64', cpus: 4, avx2: true, total_memory_bytes: 8 * 2 ** 30, available_memory_bytes: 4 * 2 ** 30, compatible: true },
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('retrorb-v1', JSON.stringify({ version: 2, state: { preferences: { language: 'en', animationsEnabled: false } } })));
  await page.route(/^https?:\/\/[^/]+\/api\//, (route) => {
    const path = new URL(route.request().url()).pathname;
    const data = path === '/api/providers' ? { providers: [{ id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'blue', texture: 'dots' }] }
      : path === '/api/consoles' ? { consoles: [] }
      : path === '/api/metadata/launchbox/game' ? { found: false, game: null }
      : path === '/api/health' ? { status: 'ok', game_running: false }
      : path.startsWith('/api/ai/local') ? localStatus : {};
    return route.fulfill({ json: data });
  });
});

test('local is default and switching/installing/removing preserves API settings', async ({ page }) => {
  let installed = false;
  await page.route('**/api/ai/local**', (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith('/install')) installed = true;
    if (route.request().method() === 'DELETE') installed = false;
    return route.fulfill({ json: { ...localStatus, installed } });
  });
  await page.goto('/#/settings?tab=ai');
  await expect(page.getByRole('button', { name: 'Local AI', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Install local AI', exact: true })).toBeEnabled();
  await page.getByRole('button', { name: 'API · Hugging Face', exact: true }).click();
  await page.getByLabel('Hugging Face Key', { exact: true }).fill('hf_saved_key');
  await page.getByLabel('Hugging Face model', { exact: true }).fill('org/custom');
  await page.getByRole('button', { name: 'Local AI', exact: true }).click();
  await page.getByRole('button', { name: 'Install local AI', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Remove local AI', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Remove local AI', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Install local AI', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'API · Hugging Face', exact: true }).click();
  await expect(page.getByLabel('Hugging Face Key', { exact: true })).toHaveValue('hf_saved_key');
  await expect(page.getByLabel('Hugging Face model', { exact: true })).toHaveValue('org/custom');
});

test('original stays visible during local generation and invalid output never replaces it', async ({ page }) => {
  const original = 'Original source description about mountain bike racing.';
  await page.route('**/api/game?**', (route) => route.fulfill({ json: { source: 'romsfun', label: 'RomsFun', game: {
    name: 'Downhill Domination', description: original, release_date: null, reviews_count: null, stars_rate: null,
    publisher: null, regions: [], icon: null, screenshots: [], downloads: [], genres: ['Racing'], developer: 'Verified studio',
  } } }));
  const bodies: Record<string, unknown>[] = [];
  let release!: () => void;
  const gate = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/ai/describe', async (route) => {
    bodies.push(route.request().postDataJSON());
    expect(route.request().headers()['x-hf-token']).toBeUndefined();
    await gate;
    await route.fulfill({ json: { available: false, description: null, model, reason: 'generation_failed' } }).catch(() => {});
  });
  await page.goto('/#/game?source=romsfun&url=https%3A%2F%2Fromsfun.com%2Froms%2Fdownhill.html');
  await expect(page.getByText(original, { exact: true })).toBeVisible();
  await expect(page.getByText('Enhancing description…', { exact: true })).toBeVisible();
  release();
  await expect(page.getByText('The original description is shown because a valid enhancement could not be generated.', { exact: true })).toBeVisible();
  await expect(page.getByText(original, { exact: true })).toBeVisible();
  expect(bodies[0]).toMatchObject({ provider: 'local', metadata: { genres: ['Racing'], developer: 'Verified studio' } });
  await expect(page.getByRole('button', { name: 'AI', exact: true })).toBeVisible();
});

test('automatic local enhancement renders safe Markdown after generation', async ({ page }) => {
  await page.route('**/api/game?**', (route) => route.fulfill({ json: { source: 'romsfun', label: 'RomsFun', game: {
    name: 'Racing Game', description: 'Original racing game description.', release_date: null, reviews_count: null,
    stars_rate: null, publisher: null, regions: [], icon: null, screenshots: [], downloads: [],
  } } }));
  await page.route('**/api/ai/describe', (route) => route.fulfill({ json: { available: true, model, description: '## Overview\nEnhanced source-backed description.\n\n## Key Features\n- Racing.\n\n<script>window.untrusted=true</script>\n[unsafe](javascript:alert(1))' } }));
  await page.goto('/#/game?source=romsfun&url=https%3A%2F%2Fromsfun.com%2Froms%2Fracing.html');
  await expect(page.getByText('Enhanced source-backed description.', { exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'unsafe', exact: true })).toHaveCount(0);
  expect(await page.evaluate(() => 'untrusted' in window)).toBe(false);
});
