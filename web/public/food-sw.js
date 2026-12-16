// Single root-scope service worker of the WebApp: the offline app shell and
// the cook-mode photo cache (`/api/v1/images`, story F8-3). Plain JavaScript,
// no Vite plugins: the file is copied from `web/public/` to the build root as
// is, so it must not import anything. `web/src/pwa.ts` registers it at startup
// with scope "/"; cook mode registers the same file again (idempotent).
//
// Two caches:
//   * `food-images-v1` - step photos, cache-first: a photo opens without a
//     network after the first opening;
//   * `app-shell-v1` - the WebApp itself: the `/app/` index is the offline
//     fallback of every SPA route, static files are cached on first use.
// API responses are never cached, photos are the only exception. Old caches
// are dropped on activation and a new worker takes over at once.

const IMAGE_CACHE = "food-images-v1";
const SHELL_CACHE = "app-shell-v1";
const IMAGE_PATH = "/api/v1/images";
const APP_SHELL = "/app/";
const PRECACHE = [
  APP_SHELL,
  "/app/manifest.webmanifest",
  "/app/icons/icon-192.png",
  "/app/icons/icon-512.png",
];
const STATIC_PREFIXES = ["/app/assets/", "/app/fonts/", "/app/icons/"];
const STATIC_FILES = ["/app/manifest.webmanifest"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    (async () => {
      const cache = await caches.open(SHELL_CACHE);
      // One by one: a missing optional file must not fail the install.
      await Promise.all(
        PRECACHE.map(async (url) => {
          try {
            await cache.add(url);
          } catch {
            // Offline first visit: the shell fills on the next navigation.
          }
        }),
      );
      await self.skipWaiting();
    })(),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const keep = new Set([SHELL_CACHE, IMAGE_CACHE]);
      const keys = await caches.keys();
      await Promise.all(keys.filter((name) => !keep.has(name)).map((name) => caches.delete(name)));
      await self.clients.claim();
    })(),
  );
});

function isStatic(pathname) {
  return STATIC_FILES.includes(pathname) || STATIC_PREFIXES.some((prefix) => pathname.startsWith(prefix));
}

async function imageRequest(request) {
  const cache = await caches.open(IMAGE_CACHE);
  const hit = await cache.match(request);
  if (hit) {
    return hit;
  }
  try {
    const response = await fetch(request);
    if (response && response.ok) {
      await cache.put(request, response.clone());
    }
    return response;
  } catch (error) {
    const offline = await cache.match(request);
    if (offline) {
      return offline;
    }
    throw error;
  }
}

// Network-first for pages: a fresh index is cached as the shell, an offline
// SPA route (deep link, reload) falls back to it.
async function navigationRequest(request) {
  try {
    const response = await fetch(request);
    if (response && response.ok && new URL(response.url).pathname.startsWith(APP_SHELL)) {
      const cache = await caches.open(SHELL_CACHE);
      await cache.put(APP_SHELL, response.clone());
    }
    return response;
  } catch (error) {
    const cache = await caches.open(SHELL_CACHE);
    const shell = await cache.match(APP_SHELL);
    if (shell) {
      return shell;
    }
    throw error;
  }
}

// Cache-first for build output: Vite fingerprints assets, fonts and icons
// rarely change; the cache version moves with this file.
async function staticRequest(request) {
  const cache = await caches.open(SHELL_CACHE);
  const hit = await cache.match(request);
  if (hit) {
    return hit;
  }
  const response = await fetch(request);
  if (response && response.ok) {
    await cache.put(request, response.clone());
  }
  return response;
}

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") {
    return;
  }
  let url;
  try {
    url = new URL(request.url);
  } catch {
    return;
  }
  if (url.origin !== self.location.origin) {
    return;
  }
  if (url.pathname === IMAGE_PATH) {
    event.respondWith(imageRequest(request));
    return;
  }
  // Everything else under /api/ is live data: never cached.
  if (url.pathname.startsWith("/api/")) {
    return;
  }
  if (url.pathname === "/app" || url.pathname.startsWith("/app/")) {
    if (request.mode === "navigate" || request.destination === "document") {
      event.respondWith(navigationRequest(request));
      return;
    }
    if (isStatic(url.pathname)) {
      event.respondWith(staticRequest(request));
    }
  }
});
