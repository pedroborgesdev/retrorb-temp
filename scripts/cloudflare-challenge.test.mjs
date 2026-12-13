import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import test from 'node:test';
import { observeTargetResponse, isNavigationInterruption } from './cloudflare-challenge.mjs';

const target = new URL('https://files.example.com/game.7z?signature=original');
function fixture() {
  const page = new EventEmitter();
  const frame = {};
  page.mainFrame = () => frame;
  const accepted = observeTargetResponse(page, target);
  const respond = ({ status = 200, headers = {}, url = target.href, navigation = true, mainFrame = true } = {}) => {
    page.emit('response', {
      url: () => url,
      status: () => status,
      headers: () => headers,
      request: () => ({ isNavigationRequest: () => navigation, frame: () => mainFrame ? frame : {} }),
    });
  };
  return { accepted, respond };
}

test('waits for the final file navigation after clearance is issued', () => {
  const { accepted, respond } = fixture();
  respond({ status: 403, headers: { 'cf-mitigated': 'challenge' } });
  respond({ url: 'https://files.example.com/cdn-cgi/challenge-platform/flow', headers: { 'set-cookie': 'cf_clearance=test' }, navigation: false });
  assert.equal(accepted(), false);
  respond({ status: 503, headers: { 'retry-after': '300' } });
  assert.equal(accepted(), true);
});

test('accepts file headers without waiting for the file body', () => {
  const { accepted, respond } = fixture();
  respond({ status: 206 });
  assert.equal(accepted(), true);
});

test('does not treat challenges, unrelated responses, or failures as clearance', () => {
  for (const response of [
    { status: 503 },
    { status: 503, headers: { 'retry-after': '300', 'cf-mitigated': 'challenge' } },
    { status: 403 }, { status: 404 }, { status: 302 },
    { url: 'https://other.example.com/game.7z' },
    { url: 'https://files.example.com/another.7z' },
    { navigation: false }, { mainFrame: false },
  ]) {
    const { accepted, respond } = fixture();
    respond(response);
    assert.equal(accepted(), false, JSON.stringify(response));
  }
});

test('only tolerates callback errors caused by document navigation', () => {
  assert.equal(isNavigationInterruption(new Error('Execution context was destroyed, most likely because of a navigation')), true);
  assert.equal(isNavigationInterruption(new Error('Cannot find context with specified id')), true);
  assert.equal(isNavigationInterruption(new Error('challenge callback unavailable')), false);
  assert.equal(isNavigationInterruption(new Error('Target page, context or browser has been closed')), false);
});
