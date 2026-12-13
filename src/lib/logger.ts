export type ClientLogLevel = 'INFO' | 'ERROR';

export interface ClientLogEvent {
  ts: string;
  level: ClientLogLevel;
  category: string;
  msg: string;
  route?: string;
  attrs?: Record<string, unknown>;
}

export interface ClickTargetSummary {
  label: string;
  tag: string;
  role?: string;
  href?: string;
  id?: string;
}

const MAX_QUEUE_SIZE = 200;
const BATCH_FLUSH_THRESHOLD = 12;
const FLUSH_INTERVAL_MS = 1200;
const SENSITIVE_KEY_TOKENS = [
  'token',
  'secret',
  'password',
  'passwd',
  'apikey',
  'api_key',
  'authorization',
  'cookie',
  'credential',
  'signature',
  'captcha',
];
const SENSITIVE_QUERY_KEYS = new Set([
  'token',
  'access_token',
  'refresh_token',
  'key',
  'api_key',
  'apikey',
  'captcha_api_key',
  'sig',
  'signature',
  'auth',
  'authorization',
  'password',
  'secret',
]);

let queue: ClientLogEvent[] = [];
let flushTimer: ReturnType<typeof setTimeout> | null = null;
let flushing = false;
let initialized = false;
let unreadErrors = 0;
const unreadListeners = new Set<(count: number) => void>();

function resolveLogsClientUrl(): string {
  const envBase = import.meta.env?.VITE_API_BASE_URL;
  if (envBase) return `${String(envBase).replace(/\/$/, '')}/logs/client`;
  const protocol = typeof location === 'undefined' ? 'http:' : location.protocol;
  const desktopPort = typeof window !== 'undefined' ? window.desktop?.apiPort : undefined;
  const port = desktopPort || import.meta.env?.VITE_LOCAL_API_PORT || '5000';
  const base = protocol === 'file:' ? `http://127.0.0.1:${port}/api` : '/api';
  return `${base.replace(/\/$/, '')}/logs/client`;
}

function currentRouteString(): string {
  if (typeof window === 'undefined') return '';
  if (window.location.hash) {
    const rawHash = window.location.hash.replace(/^#/, '');
    const [pathname, search = ''] = rawHash.split('?');
    return `${pathname}${search ? `?${sanitizeRouteSearch(search)}` : ''}`;
  }
  const search = sanitizeRouteSearch(window.location.search);
  return `${window.location.pathname}${search ? `?${search}` : ''}`;
}

export function sanitizeRouteSearch(search: string): string {
  const cleaned = search.replace(/^\?/, '').trim();
  if (!cleaned) return '';
  const params = new URLSearchParams(cleaned);
  let mutated = false;
  for (const key of [...params.keys()]) {
    const lower = key.toLowerCase();
    if (SENSITIVE_QUERY_KEYS.has(lower) || SENSITIVE_KEY_TOKENS.some((tok) => lower.includes(tok))) {
      params.set(key, 'REDACTED');
      mutated = true;
    }
  }
  return mutated ? params.toString() : params.toString();
}

function truncate(value: string, maxLen = 160): string {
  const normalized = value.replace(/\s+/g, ' ').trim();
  if (normalized.length <= maxLen) return normalized;
  return `${normalized.slice(0, maxLen - 1)}…`;
}

function sanitizeAttrs(attrs?: Record<string, unknown>): Record<string, unknown> | undefined {
  if (!attrs) return undefined;
  const out: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(attrs)) {
    if (!key) continue;
    const lower = key.toLowerCase();
    if (SENSITIVE_KEY_TOKENS.some((tok) => lower.includes(tok))) {
      out[key] = '[REDACTED]';
      continue;
    }
    if (typeof value === 'string') {
      if (/^bearer\s+/i.test(value.trim()) || /^(hf_|ghp_|github_pat_)/i.test(value.trim())) {
        out[key] = '[REDACTED]';
      } else {
        out[key] = truncate(value, 500);
      }
    } else if (typeof value === 'number' || typeof value === 'boolean' || value === null) {
      out[key] = value;
    } else if (value !== undefined) {
      try {
        out[key] = truncate(JSON.stringify(value), 500);
      } catch {
        out[key] = String(value);
      }
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function describeClickTarget(target: EventTarget | null): ClickTargetSummary | null {
  if (!target || typeof target !== 'object') return null;
  const el = target as {
    closest?: (selector: string) => Element | null;
    tagName?: string;
    id?: string;
    getAttribute?: (name: string) => string | null;
    textContent?: string | null;
    type?: string;
  };
  if (typeof el.closest !== 'function') return null;
  if (el.closest('[data-log-ignore="true"]')) return null;

  const interactive = (el.closest(
    'button, a, [role="button"], [role="tab"], [role="menuitem"], [role="option"], input, select, textarea, summary, [data-log-label]',
  ) ?? el) as unknown as Element & { type?: string };

  const tag = String(interactive.tagName || 'element').toLowerCase();
  const role = interactive.getAttribute('role') || undefined;
  const id = interactive.getAttribute('id') || undefined;
  const rawHref = interactive.getAttribute('href');
  const href = rawHref ? truncate(rawHref.split('?')[0] || rawHref, 120) : undefined;
  const explicitLabel = interactive.getAttribute('data-log-label');
  const ariaLabel = interactive.getAttribute('aria-label');
  const titleAttr = interactive.getAttribute('title');
  const inputName = interactive.getAttribute('name') || '';

  const isSecretInput =
    tag === 'input' &&
    (String((interactive as HTMLInputElement).type || '').toLowerCase() === 'password' ||
      SENSITIVE_KEY_TOKENS.some(
        (tok) =>
          inputName.toLowerCase().includes(tok) ||
          (ariaLabel || '').toLowerCase().includes(tok) ||
          (id || '').toLowerCase().includes(tok),
      ));

  const rawText = isSecretInput ? '' : truncate(interactive.textContent || '', 80);
  const label = truncate(
    explicitLabel || ariaLabel || titleAttr || rawText || (href ? `${tag} ${href}` : id ? `#${id}` : tag),
    80,
  );
  if (!label) return null;

  return {
    label,
    tag,
    ...(role ? { role } : {}),
    ...(href ? { href } : {}),
    ...(id ? { id } : {}),
  };
}

function notifyUnread() {
  for (const listener of unreadListeners) {
    listener(unreadErrors);
  }
}

export function getUnreadErrorCount(): number {
  return unreadErrors;
}

export function markLogsViewed(): void {
  if (unreadErrors === 0) return;
  unreadErrors = 0;
  notifyUnread();
}

export function subscribeUnreadErrors(listener: (count: number) => void): () => void {
  unreadListeners.add(listener);
  return () => {
    unreadListeners.delete(listener);
  };
}

function scheduleFlush(): void {
  if (flushTimer || typeof setTimeout === 'undefined') return;
  flushTimer = setTimeout(() => {
    flushTimer = null;
    void flushLogs();
  }, FLUSH_INTERVAL_MS);
}

export function enqueueClientLog(
  level: ClientLogLevel,
  category: string,
  msg: string,
  attrs?: Record<string, unknown>,
): void {
  if (typeof window === 'undefined' || !msg.trim()) return;

  const event: ClientLogEvent = {
    ts: new Date().toISOString(),
    level,
    category: truncate(category || 'ui', 80),
    msg: truncate(msg, 400),
    route: currentRouteString(),
    attrs: sanitizeAttrs(attrs),
  };

  if (queue.length >= MAX_QUEUE_SIZE) {
    queue.shift();
  }
  queue.push(event);

  if (level === 'ERROR') {
    unreadErrors += 1;
    notifyUnread();
    void flushLogs();
    return;
  }

  if (queue.length >= BATCH_FLUSH_THRESHOLD) {
    void flushLogs();
  } else {
    scheduleFlush();
  }
}

export function logInfo(category: string, msg: string, attrs?: Record<string, unknown>): void {
  enqueueClientLog('INFO', category, msg, attrs);
}

export function logError(category: string, msg: string, attrs?: Record<string, unknown>): void {
  enqueueClientLog('ERROR', category, msg, attrs);
}

export async function flushLogs(options: { keepalive?: boolean } = {}): Promise<void> {
  if (typeof fetch === 'undefined' || flushing || queue.length === 0) return;
  if (flushTimer) {
    clearTimeout(flushTimer);
    flushTimer = null;
  }

  const batch = queue.splice(0, 100);
  flushing = true;
  try {
    await fetch(resolveLogsClientUrl(), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ events: batch }),
      keepalive: Boolean(options.keepalive),
    });
  } catch {
    // Telemetry must never crash UI or enter a retry loop on backend unavailability.
  } finally {
    flushing = false;
    if (queue.length > 0 && !options.keepalive) {
      scheduleFlush();
    }
  }
}

export function initFrontendTracing(): void {
  if (initialized || typeof window === 'undefined' || typeof document === 'undefined') return;
  initialized = true;

  document.addEventListener(
    'click',
    (event) => {
      const target = describeClickTarget(event.target);
      if (!target) return;
      logInfo('ui.click', `Click: ${target.label}`, {
        tag: target.tag,
        ...(target.role ? { role: target.role } : {}),
        ...(target.href ? { href: target.href } : {}),
        ...(target.id ? { id: target.id } : {}),
      });
    },
    { capture: true, passive: true },
  );

  window.addEventListener('error', (event) => {
    logError('ui.error', event.message || 'UI runtime error', {
      filename: event.filename || undefined,
      lineno: event.lineno || undefined,
      colno: event.colno || undefined,
    });
  });

  window.addEventListener('unhandledrejection', (event) => {
    const reason =
      event.reason instanceof Error
        ? event.reason.message
        : typeof event.reason === 'string'
          ? event.reason
          : 'Unhandled promise rejection';
    logError('ui.unhandled_rejection', reason, {
      stack: event.reason instanceof Error ? event.reason.stack : undefined,
    });
  });

  window.addEventListener('pagehide', () => {
    void flushLogs({ keepalive: true });
  });

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') {
      void flushLogs({ keepalive: true });
    }
  });
}

export function _resetLoggerForTests(): void {
  if (flushTimer) {
    clearTimeout(flushTimer);
    flushTimer = null;
  }
  queue = [];
  flushing = false;
  initialized = false;
  unreadErrors = 0;
  unreadListeners.clear();
}
