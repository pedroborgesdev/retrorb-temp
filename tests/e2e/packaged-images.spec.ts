import { expect, test } from '@playwright/test';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

test('file-based desktop pages can load covers from the local API on dynamic ports', async ({ page }) => {
  const source = await readFile('index.html', 'utf8');
  const csp = source.match(/http-equiv="Content-Security-Policy" content="([^"]+)"/)?.[1];
  expect(csp).toBeTruthy();
  const png = await readFile('public/icons/retrorb-32.png');
  const requested: string[] = [];
  const server = createServer((request, response) => {
    requested.push(request.url ?? '');
    response.writeHead(200, { 'Content-Type': 'image/png' });
    response.end(png);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('Missing local image server address');
  const directory = await mkdtemp(path.join(tmpdir(), 'retrorb-packaged-images-'));
  try {
    const file = path.join(directory, 'index.html');
    await writeFile(file, `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="${csp}"></head><body>
      <img id="numeric-cover" src="http://127.0.0.1:${address.port}/api/image?url=https%3A%2F%2Fimages.launchbox-app.com%2Fcover.jpg&amp;w=64">
      <img id="localhost-cover" src="http://localhost:${address.port}/api/image?url=https%3A%2F%2Fimages.launchbox-app.com%2Fcover.jpg&amp;w=360">
    </body></html>`);
    await page.goto(pathToFileURL(file).href);
    for (const id of ['numeric-cover', 'localhost-cover']) {
      await expect.poll(() => page.locator(`#${id}`).evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0)).toBe(true);
    }
    expect(requested.filter((url) => url.startsWith('/api/image?'))).toHaveLength(2);

    // The desktop fix must not allow arbitrary remote HTTP images.
    const violation = await page.evaluate(() => new Promise<string>((resolve) => {
      document.addEventListener('securitypolicyviolation', (event) => {
        if (event.effectiveDirective === 'img-src') resolve(event.blockedURI);
      }, { once: true });
      const image = new Image();
      image.src = 'http://untrusted.invalid/cover.jpg';
      document.body.append(image);
    }));
    expect(violation).toBe('http://untrusted.invalid/cover.jpg');
  } finally {
    server.closeAllConnections();
    await new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    await rm(directory, { recursive: true, force: true });
  }
});
