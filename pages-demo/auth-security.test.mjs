import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';

const dir = path.dirname(new URL(import.meta.url).pathname);

test('pages-demo contains zero deterministic password generation or implicit OAuth token flow', () => {
  const files = ['app.js', 'signin.html', 'setup.html', 'data-deletion.html', 'workspace.html', 'admin.html'];
  for (const name of files) {
    const src = fs.readFileSync(path.join(dir, name), 'utf8');
    assert.doesNotMatch(src, /SaOs_/, `${name} must not contain retired SaOs_ password prefix`);
    assert.doesNotMatch(src, /computeInternalAuthPassword/, `${name} must not define/call computeInternalAuthPassword`);
    assert.doesNotMatch(src, /response_type=token/, `${name} must not use OAuth implicit access_token grant`);
    assert.doesNotMatch(src, /initTokenClient/, `${name} must not use GIS implicit access_token client`);
    assert.doesNotMatch(src, /oauth2\/v3\/userinfo/, `${name} must not trust client-side userinfo for login identity`);
  }
});

test('signin.html enforces cryptographic state, nonce, and PKCE S256', () => {
  const src = fs.readFileSync(path.join(dir, 'signin.html'), 'utf8');
  assert.match(src, /response_type=code/);
  assert.match(src, /code_challenge_method=S256/);
  assert.match(src, /returnedState\s*!==\s*tx\.state/);
  assert.match(src, /google\.accounts\.id\.initialize/);
  assert.match(src, /nonce:/);
});

test('app.js routes Google auth strictly through backend verification endpoints', () => {
  const src = fs.readFileSync(path.join(dir, 'app.js'), 'utf8');
  assert.match(src, /\/auth\/google\/code/);
  assert.match(src, /\/auth\/google/);
  assert.doesNotMatch(src, /\/auth\/login/);
  assert.doesNotMatch(src, /\/auth\/register/);
});

test('all pages-demo HTML files share one cache-buster version', () => {
  const versions = new Set();
  for (const f of fs.readdirSync(dir).filter(x => x.endsWith('.html'))) {
    const html = fs.readFileSync(path.join(dir, f), 'utf8');
    for (const m of html.matchAll(/(?:styles\.css|app\.js)\?v=([a-zA-Z0-9_-]+)/g)) {
      versions.add(m[1]);
    }
  }
  assert.equal(versions.size, 1, `Expected 1 cache-buster version, got: ${[...versions].join(', ')}`);
});

test('Google-only account deletion uses fresh reauth grant without stale hasDerivedCred', () => {
  const app = fs.readFileSync(path.join(dir, 'app.js'), 'utf8');
  const signin = fs.readFileSync(path.join(dir, 'signin.html'), 'utf8');
  const workspace = fs.readFileSync(path.join(dir, 'workspace.html'), 'utf8');

  assert.doesNotMatch(app, /hasDerivedCred/);
  assert.match(app, /\/auth\/reauth\/google/);
  assert.match(app, /reauth_grant/);
  assert.match(app, /sessionStorage\.getItem\(DELETE_REAUTH_GRANT_KEY\)/);
  assert.doesNotMatch(app, /localStorage\.setItem\(DELETE_REAUTH_GRANT_KEY/);

  assert.match(signin, /reauth=delete|reauth.*delete/);
  assert.match(signin, /\/auth\/reauth\/google\/code/);
  assert.match(signin, /var prevEmail =/);
  assert.match(workspace, /delete_reauth/);
});
