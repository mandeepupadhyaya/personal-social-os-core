import test from 'node:test';
import assert from 'node:assert/strict';
import { handleRequest } from './worker.js';

function makeMockFetch(captured) {
  return async (url) => {
    captured.push(url);
    return new Response('<html>' + url + '</html>', {
      status: url.includes('does-not-exist') ? 404 : 200,
      headers: { 'Content-Type': 'text/html; charset=utf-8' },
    });
  };
}

test('logged-out / serves index.html with security headers, no-store, Vary: Cookie, and no noindex', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const res = await handleRequest(new Request('https://liftx.me/'), { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 200);
  assert.equal(captured[0], 'https://origin.test/index.html');
  assert.equal(res.headers.get('X-Robots-Tag'), null);
  assert.equal(res.headers.get('X-Content-Type-Options'), 'nosniff');
  assert.equal(res.headers.get('X-Frame-Options'), 'DENY');
  assert.match(res.headers.get('Cache-Control'), /no-store/);
  assert.equal(res.headers.get('Vary'), 'Cookie');
});

test('signed-in / (liftx_signed_in=1) serves workspace.html with no-store & noindex', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const req = new Request('https://liftx.me/', { headers: { Cookie: 'liftx_signed_in=1' } });
  const res = await handleRequest(req, { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 200);
  assert.equal(captured[0], 'https://origin.test/workspace.html');
  assert.equal(res.headers.get('X-Robots-Tag'), 'noindex, nofollow');
  assert.match(res.headers.get('Cache-Control'), /no-store/);
});

test('signed-in / (HttpOnly liftx_session) serves workspace.html', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const req = new Request('https://liftx.me/', { headers: { Cookie: 'liftx_session=abc123' } });
  const res = await handleRequest(req, { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(captured[0], 'https://origin.test/workspace.html');
});

test('signed-in /?landing=1 serves marketing index.html escape hatch', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const req = new Request('https://liftx.me/?landing=1', { headers: { Cookie: 'liftx_signed_in=1' } });
  const res = await handleRequest(req, { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(captured[0], 'https://origin.test/index.html?landing=1');
});

test('signed-in /workspace.html redirects 302 to / with no-store & Vary: Cookie', async () => {
  const req = new Request('https://liftx.me/workspace.html', { headers: { Cookie: 'liftx_signed_in=1' } });
  const res = await handleRequest(req, { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 302);
  assert.equal(res.headers.get('Location'), 'https://liftx.me/');
  assert.match(res.headers.get('Cache-Control'), /no-store/);
  assert.equal(res.headers.get('Vary'), 'Cookie');
});

test('workspace.html?app=1 serves workspace.html directly without redirecting (breaks stale / cache)', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const req = new Request('https://liftx.me/workspace.html?app=1', { headers: { Cookie: 'liftx_signed_in=1' } });
  const res = await handleRequest(req, { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 200);
  assert.equal(captured[0], 'https://origin.test/workspace.html?app=1');
  assert.match(res.headers.get('Cache-Control'), /no-store/);
  assert.equal(res.headers.get('Vary'), 'Cookie');
});

test('/?app=1 serves workspace.html even if cookie is absent', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const res = await handleRequest(new Request('https://liftx.me/?app=1'), { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 200);
  assert.equal(captured[0], 'https://origin.test/workspace.html?app=1');
  assert.match(res.headers.get('Cache-Control'), /no-store/);
});

test('/signin and /setup send no-store + Vary: Cookie', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  for (const p of ['/signin', '/signin.html', '/setup', '/setup.html', '/index.html']) {
    const res = await handleRequest(new Request('https://liftx.me' + p), { ORIGIN_BASE: 'https://origin.test' });
    assert.equal(res.status, 200);
    assert.match(res.headers.get('Cache-Control'), /no-store/, p);
    assert.equal(res.headers.get('Vary'), 'Cookie', p);
  }
});

test('extensionless routes rewrite cleanly and /admin adds noindex + no-store', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const r1 = await handleRequest(new Request('https://liftx.me/privacy'), { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(captured[0], 'https://origin.test/privacy.html');
  assert.equal(r1.headers.get('X-Robots-Tag'), null);
  const r2 = await handleRequest(new Request('https://liftx.me/admin'), { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(captured[1], 'https://origin.test/admin.html');
  assert.equal(r2.headers.get('X-Robots-Tag'), 'noindex, nofollow');
  assert.match(r2.headers.get('Cache-Control'), /no-store/);
});

test('unknown path passes through 404 from origin', async () => {
  const captured = [];
  globalThis.fetch = makeMockFetch(captured);
  const res = await handleRequest(new Request('https://liftx.me/does-not-exist'), { ORIGIN_BASE: 'https://origin.test' });
  assert.equal(res.status, 404);
});
