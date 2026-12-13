import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  _resetLoggerForTests,
  describeClickTarget,
  flushLogs,
  getUnreadErrorCount,
  logError,
  logInfo,
  markLogsViewed,
  sanitizeRouteSearch,
} from './logger';

describe('logger helpers', () => {
  beforeEach(() => {
    _resetLoggerForTests();
  });

  afterEach(() => {
    _resetLoggerForTests();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('redacts sensitive query parameters in route searches', () => {
    const cleaned = sanitizeRouteSearch('?source=vimm&api_key=my-secret&token=123&q=mario');
    expect(cleaned).not.toContain('my-secret');
    expect(cleaned).not.toContain('token=123');
    expect(cleaned).toContain('q=mario');
    expect(cleaned).toContain('source=vimm');
  });

  it('describes interactive targets and ignores elements inside data-log-ignore', () => {
    const ignoredChild = {
      closest: (sel: string) => (sel === '[data-log-ignore="true"]' ? {} : null),
    } as unknown as EventTarget;
    expect(describeClickTarget(ignoredChild)).toBeNull();

    const buttonEl = {
      tagName: 'BUTTON',
      textContent: 'Baixar',
      getAttribute: (name: string) => (name === 'aria-label' ? 'Baixar jogo' : null),
    };
    const svgChild = {
      closest: (sel: string) => (sel === '[data-log-ignore="true"]' ? null : buttonEl),
    } as unknown as EventTarget;
    expect(describeClickTarget(svgChild)).toEqual({
      label: 'Baixar jogo',
      tag: 'button',
    });

    const passwordInput = {
      tagName: 'INPUT',
      type: 'password',
      textContent: 'should-never-appear',
      getAttribute: (name: string) => (name === 'aria-label' ? '2Captcha API key' : name === 'name' ? 'captcha_key' : null),
      closest: (sel: string) => (sel === '[data-log-ignore="true"]' ? null : passwordInput),
    } as unknown as Element & EventTarget;
    expect(describeClickTarget(passwordInput)).toEqual({
      label: '2Captcha API key',
      tag: 'input',
    });
  });

  it('batches INFO logs, immediately flushes ERROR logs, tracks unread count, and swallows fetch failures', async () => {
    const fetchMock = vi.fn().mockRejectedValue(new Error('offline'));
    vi.stubGlobal('window', {
      location: { pathname: '/library', search: '?token=abc', hash: '' },
    });
    vi.stubGlobal('location', { protocol: 'http:' });
    vi.stubGlobal('fetch', fetchMock);

    logInfo('ui.click', 'Clique: Explorar', { tag: 'a', token: 'Bearer xyz' });
    expect(fetchMock).not.toHaveBeenCalled();

    logError('ui.api', 'GET /api/game -> 500', { status: 500 });
    expect(getUnreadErrorCount()).toBe(1);
    await Promise.resolve();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/logs/client');
    const body = JSON.parse(String(init.body));
    expect(body.events).toHaveLength(2);
    expect(body.events[0].attrs.token).toBe('[REDACTED]');
    expect(body.events[0].route).toContain('token=REDACTED');
    expect(body.events[1].level).toBe('ERROR');

    markLogsViewed();
    expect(getUnreadErrorCount()).toBe(0);
    await expect(flushLogs()).resolves.toBeUndefined();
  });
});
