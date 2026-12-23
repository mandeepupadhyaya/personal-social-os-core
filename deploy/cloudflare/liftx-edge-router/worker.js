/**
 * LIFTX Edge Router (Cloudflare Worker)
 *
 * Serves BOTH the public landing page (index.html) AND the authenticated
 * workspace dashboard (workspace.html) at https://liftx.me/ — with clean
 * extensionless URLs for /signin, /setup, /admin, /privacy, /terms,
 * /security, and /data-deletion.
 *
 * Origin: GitHub Pages (set ORIGIN_BASE in wrangler.toml).
 * Auth hint: Checks HttpOnly `liftx_session` cookie (preferred once backend
 * cookie auth ships) or the non-secret `liftx_signed_in=1` routing flag set
 * by pages-demo/app.js.
 */

const EXTENSIONLESS_ROUTES = {
  '/signin': '/signin.html',
  '/setup': '/setup.html',
  '/admin': '/admin.html',
  '/privacy': '/privacy.html',
  '/terms': '/terms.html',
  '/security': '/security.html',
  '/data-deletion': '/data-deletion.html',
};

const NOINDEX_PATHS = new Set(['/admin', '/admin.html', '/setup', '/setup.html', '/workspace.html']);

function hasCookie(cookieHeader, name, expectedValue) {
  if (!cookieHeader) return false;
  const pairs = cookieHeader.split(';');
  for (const part of pairs) {
    const idx = part.indexOf('=');
    if (idx === -1) continue;
    const k = part.slice(0, idx).trim();
    const v = part.slice(idx + 1).trim();
    if (k !== name) continue;
    if (expectedValue === undefined) return v.length > 0;
    return v === expectedValue;
  }
  return false;
}

function isSignedInRequest(request) {
  const cookie = request.headers.get('Cookie') || '';
  return hasCookie(cookie, 'liftx_session') || hasCookie(cookie, 'liftx_signed_in', '1');
}

function withSecurityHeaders(response, { noStore = false, noIndex = false } = {}) {
  const headers = new Headers(response.headers);
  headers.set('X-Content-Type-Options', 'nosniff');
  headers.set('Referrer-Policy', 'strict-origin-when-cross-origin');
  headers.set('X-Frame-Options', 'DENY');
  headers.set('Permissions-Policy', 'camera=(), geolocation=(), payment=()');
  if (noStore) {
    headers.set('Cache-Control', 'private, no-store, no-cache, must-revalidate');
    headers.set('Vary', 'Cookie');
  }
  if (noIndex) {
    headers.set('X-Robots-Tag', 'noindex, nofollow');
  }
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

async function fetchOrigin(originBase, pathname, search, request) {
  const target = new URL(pathname + (search || ''), originBase);
  return fetch(target.toString(), {
    method: request.method,
    headers: {
      'Accept': request.headers.get('Accept') || '*/*',
      'User-Agent': request.headers.get('User-Agent') || 'LIFTX-Edge-Router',
    },
    redirect: 'manual',
  });
}

export async function handleRequest(request, env = {}) {
  const url = new URL(request.url);
  const originBase = (env.ORIGIN_BASE || 'https://mandeepupadhyaya.github.io').replace(/\/+$/, '');
  const originPrefix = (env.ORIGIN_PATH_PREFIX || '').replace(/\/+$/, '');
  const pathname = url.pathname === '/' ? '/' : url.pathname.replace(/\/+$/, '');
  const signedIn = isSignedInRequest(request);
  const forceLanding = url.searchParams.get('landing') === '1';

  // Only rewrite GET / HEAD navigations; pass everything else straight through.
  if (request.method !== 'GET' && request.method !== 'HEAD') {
    const res = await fetchOrigin(originBase, originPrefix + url.pathname, url.search, request);
    return withSecurityHeaders(res);
  }

  // Root URL: `/` serves workspace.html when signed in, index.html when signed out.
  if (pathname === '/') {
    if (signedIn && !forceLanding) {
      const res = await fetchOrigin(originBase, originPrefix + '/workspace.html', url.search, request);
      return withSecurityHeaders(res, { noStore: true, noIndex: true });
    }
    const res = await fetchOrigin(originBase, originPrefix + '/index.html', url.search, request);
    return withSecurityHeaders(res);
  }

  // Redirect legacy /workspace.html -> / when signed in so the URL stays clean.
  if (pathname === '/workspace.html' && signedIn) {
    return Response.redirect(new URL('/' + url.search, url.origin).toString(), 302);
  }

  // Canonical clean redirect: /signin.html -> /signin, /privacy.html -> /privacy, etc.
  if (env.REDIRECT_HTML_EXTENSIONS === 'true') {
    for (const [cleanPath, htmlPath] of Object.entries(EXTENSIONLESS_ROUTES)) {
      if (pathname === htmlPath) {
        return Response.redirect(new URL(cleanPath + url.search, url.origin).toString(), 301);
      }
    }
  }

  // Serve extensionless routes by rewriting internally to the matching .html file.
  if (EXTENSIONLESS_ROUTES[pathname]) {
    const htmlPath = EXTENSIONLESS_ROUTES[pathname];
    const res = await fetchOrigin(originBase, originPrefix + htmlPath, url.search, request);
    const isPrivate = NOINDEX_PATHS.has(pathname) || NOINDEX_PATHS.has(htmlPath);
    return withSecurityHeaders(res, { noStore: isPrivate && pathname === '/admin', noIndex: isPrivate });
  }

  // Pass through all static assets, /robots.txt, /sitemap.xml, and 404s.
  const res = await fetchOrigin(originBase, originPrefix + url.pathname, url.search, request);
  const isPrivate = NOINDEX_PATHS.has(pathname);
  return withSecurityHeaders(res, { noStore: isPrivate && pathname === '/admin.html', noIndex: isPrivate });
}

export default {
  fetch(request, env) {
    return handleRequest(request, env);
  },
};
