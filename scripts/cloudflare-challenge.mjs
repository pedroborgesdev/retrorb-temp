import { chromium } from 'playwright';
import { isIP } from 'node:net';
import { pathToFileURL } from 'node:url';

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function readInput() {
  let data = '';
  for await (const chunk of process.stdin) {
    data += chunk;
    if (data.length > 12_000) throw new Error('invalid input');
  }
  const input = JSON.parse(data);
  const target = new URL(input.url);
  if (target.protocol !== 'https:' || target.username || target.password || !input.apiKey || input.apiKey.length > 4096 || !isIP(input.pinnedIP)) {
    throw new Error('invalid input');
  }
  return { ...input, target };
}

async function captchaRequest(path, payload) {
  const response = await fetch(`https://api.2captcha.com/${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal: AbortSignal.timeout(30_000),
  });
  if (!response.ok) throw new Error('captcha service unavailable');
  const result = await response.json();
  if (result.errorId !== 0) throw new Error('captcha service rejected task');
  return result;
}

async function solve(apiKey, challenge, pageURL, userAgent) {
  const created = await captchaRequest('createTask', {
    clientKey: apiKey,
    task: {
      type: 'TurnstileTaskProxyless',
      websiteURL: pageURL,
      websiteKey: challenge.siteKey,
      action: challenge.action,
      data: challenge.data,
      pagedata: challenge.pageData,
      userAgent,
    },
  });
  if (!Number.isInteger(created.taskId)) throw new Error('captcha task missing');
  const deadline = Date.now() + 120_000;
  while (Date.now() < deadline) {
    await wait(5000);
    const result = await captchaRequest('getTaskResult', { clientKey: apiKey, taskId: created.taskId });
    if (result.status === 'ready' && typeof result.solution?.token === 'string') {
      return result.solution;
    }
  }
  throw new Error('captcha task timed out');
}

async function captureChallenge(page) {
  const deadline = Date.now() + 35_000;
  while (Date.now() < deadline) {
    for (const frame of page.frames()) {
      try {
        const challenge = await frame.evaluate(() => {
          const value = window.__retrorbChallenge;
          if (!value) return null;
          const { siteKey, data, pageData, action } = value;
          return { siteKey, data, pageData, action };
        });
        if (challenge?.siteKey && challenge.data && challenge.pageData && challenge.action) {
          return { frame, challenge };
        }
      } catch { /* The frame may have navigated. */ }
    }
    await wait(150);
  }
  throw new Error('challenge parameters unavailable');
}

// A clearance cookie can appear before Cloudflare submits its final form.
// Observe that navigation: evaluating another fetch while it commits races with
// document destruction, and can incorrectly reject a successful challenge.
export function observeTargetResponse(page, target) {
  let accepted = false;
  page.on('response', (response) => {
    const request = response.request();
    const url = new URL(response.url());
    if (!request.isNavigationRequest() || request.frame() !== page.mainFrame() ||
        url.origin !== target.origin || url.pathname !== target.pathname) return;
    const headers = response.headers();
    const status = response.status();
    if (headers['cf-mitigated'] === 'challenge') return;
    if ((status >= 200 && status < 300) || (status === 503 && headers['retry-after'])) {
      accepted = true;
    }
  });
  return () => accepted;
}

export function isNavigationInterruption(error) {
  return /Execution context was destroyed|Cannot find context with specified id/.test(error.message);
}

async function main() {
  const { target, apiKey, userAgent, pinnedIP } = await readInput();
  const pinnedAddress = isIP(pinnedIP) === 6 ? `[${pinnedIP}]` : pinnedIP;
  const browser = await chromium.launch({
    channel: 'chrome', headless: true, chromiumSandbox: true,
    args: [`--host-resolver-rules=MAP ${target.hostname} ${pinnedAddress}`, '--proxy-server=direct://', '--proxy-bypass-list=*'],
    ...(process.env.RETRORB_CHROME_PATH ? { executablePath: process.env.RETRORB_CHROME_PATH } : {}),
  });
  try {
    const context = await browser.newContext({ userAgent, acceptDownloads: false });
    await context.route('**/*', (route) => {
      try {
        const url = new URL(route.request().url());
        const allowed = url.protocol === 'https:' &&
          (url.hostname === target.hostname || url.hostname === 'challenges.cloudflare.com' || url.hostname.endsWith('.challenges.cloudflare.com'));
        if (allowed) return route.continue();
      } catch { /* Block invalid URLs. */ }
      return route.abort();
    });
    await context.addInitScript(() => {
      const hook = () => {
        const turnstile = window.turnstile;
        if (!turnstile || typeof turnstile.render !== 'function' || turnstile.__retrorbHooked) return;
        turnstile.__retrorbHooked = true;
        turnstile.render = (_container, options) => {
          window.__retrorbChallenge = {
            siteKey: options.sitekey,
            data: options.cData,
            pageData: options.chlPageData,
            action: options.action,
            callback: options.callback,
          };
          return 'retrorb-challenge';
        };
      };
      hook();
      setInterval(hook, 1);
    });
    const page = await context.newPage();
    const targetAccepted = observeTargetResponse(page, target);
    page.on('download', (download) => { void download.cancel(); });
    await page.goto(target.href, { waitUntil: 'domcontentloaded', timeout: 30_000 });
    const { frame, challenge } = await captureChallenge(page);
    const solution = await solve(apiKey, challenge, target.href, userAgent);
    const returnedUA = solution.userAgent ?? solution.useragent;
    const solvedUA = typeof returnedUA === 'string' && returnedUA.length < 512
      ? returnedUA : userAgent;
    if (solvedUA !== userAgent) {
      const cdp = await context.newCDPSession(page);
      await cdp.send('Network.setUserAgentOverride', { userAgent: solvedUA });
    }
    try {
      await frame.evaluate((token) => {
        const callback = window.__retrorbChallenge?.callback;
        if (typeof callback !== 'function') throw new Error('challenge callback unavailable');
        callback(token);
      }, solution.token);
    } catch (error) {
      if (!isNavigationInterruption(error)) throw error;
    }
    const deadline = Date.now() + 30_000;
    while (Date.now() < deadline) {
      const cookie = (await context.cookies(target.origin)).find((item) => item.name === 'cf_clearance');
      if (cookie?.value && targetAccepted()) {
        process.stdout.write(JSON.stringify({ cookie: cookie.value, userAgent: solvedUA }));
        return;
      }
      await wait(200);
    }
    throw new Error('clearance cookie unavailable');
  } finally {
    await browser.close();
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch(() => {
    process.stderr.write('Cloudflare challenge could not be completed.\n');
    process.exitCode = 1;
  });
}
