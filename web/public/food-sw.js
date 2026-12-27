// Single root-scope service worker of the WebApp: the offline app shell and
// the cook-mode photo cache (`/api/v1/images`, story F8-3). Plain JavaScript,
// no Vite plugins: the file is copied from `web/public/` to the build root as
// is, so it must not import anything. `web/src/pwa.ts` registers it at startup
// with scope "/"; cook mode registers the same file again (idempotent).
//
// Two caches:
//   * `food-images-v1` - step photos, cache-first: a photo opens without a
//     network after the first opening, about MAX_IMAGES newest are kept;
//   * `app-shell-v2` - the WebApp itself: the `/app/` index is the offline
//     fallback of every SPA route, static files are cached on first use.
// API responses are never cached, photos are the only exception. Old caches
// are dropped on activation and a new worker takes over at once.

const IMAGE_CACHE = "food-images-v1";
const SHELL_CACHE = "app-shell-v2";
const IMAGE_PATH = "/api/v1/images";
const APP_SHELL = "/app/";
const PRECACHE = [
  APP_SHELL,
  "/app/manifest.webmanifest",
  "/app/icons/icon-192.png",
  "/app/icons/icon-512.png",
];
const ASSET_PREFIX = "/app/assets/";
// A photo is about 170 KB: the newest 250 take some 45 MB. Build files of past
// releases are dropped as well; one release has fewer than ten of them.
const MAX_IMAGES = 250;
const MAX_ASSETS = 40;
const TRIM_EVERY = 50;
const STATIC_PREFIXES = [ASSET_PREFIX, "/app/fonts/", "/app/icons/"];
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

// Drops the oldest entries of a cache; `keys()` lists them in insertion order.
async function trim(cache, limit, prefix = "") {
  const keys = (await cache.keys()).filter((request) => new URL(request.url).pathname.startsWith(prefix));
  await Promise.all(keys.slice(0, Math.max(0, keys.length - limit)).map((request) => cache.delete(request)));
}

// Photos saved by this worker since it started, see `save`.
let savedImages = 0;

// Saves a response and never throws: the page must get its file even when the
// cache is full. Storage is small in some hosts (Telegram Desktop on Linux shows
// the Mini App in a third-party frame, where WebKit allows 100 MB), so a failed
// write drops the photos, the bulk of the space, and tries once more.
async function save(cacheName, key, response) {
  const retry = response.clone();
  try {
    const cache = await caches.open(cacheName);
    await cache.put(key, response);
    if (cacheName !== IMAGE_CACHE) {
      await trim(cache, MAX_ASSETS, ASSET_PREFIX);
    } else if (savedImages++ % TRIM_EVERY === 0) {
      // Not on every photo: WebKit reads all bodies from the disk to list keys.
      await trim(cache, MAX_IMAGES);
    }
  } catch {
    try {
      await caches.delete(IMAGE_CACHE);
      await (await caches.open(cacheName)).put(key, retry);
    } catch {
      // Still no room: the file simply stays uncached.
    }
  }
}

// A broken cache store reads as a miss, so the network still answers.
async function cached(cacheName, key) {
  try {
    return await (await caches.open(cacheName)).match(key);
  } catch {
    return undefined;
  }
}

// Cache-first for photos and build output: Vite fingerprints assets, fonts and
// icons rarely change; the cache version moves with this file. The response
// goes to the page at once, the write runs beside it.
async function cacheFirst(event, cacheName) {
  const hit = await cached(cacheName, event.request);
  if (hit) {
    return hit;
  }
  const response = await fetch(event.request);
  if (response.ok) {
    event.waitUntil(save(cacheName, event.request, response.clone()));
  }
  return response;
}

// Network-first for pages: a fresh index is cached as the shell, an offline
// SPA route (deep link, reload) falls back to it.
async function navigationRequest(event) {
  let response;
  try {
    response = await fetch(event.request);
  } catch (error) {
    const shell = await cached(SHELL_CACHE, APP_SHELL);
    if (shell) {
      return shell;
    }
    throw error;
  }
  if (response.ok && new URL(response.url).pathname.startsWith(APP_SHELL)) {
    event.waitUntil(save(SHELL_CACHE, APP_SHELL, response.clone()));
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
    event.respondWith(cacheFirst(event, IMAGE_CACHE));
    return;
  }
  // Everything else under /api/ is live data: never cached.
  if (url.pathname.startsWith("/api/")) {
    return;
  }
  if (url.pathname === "/app" || url.pathname.startsWith("/app/")) {
    if (request.mode === "navigate" || request.destination === "document") {
      event.respondWith(navigationRequest(event));
      return;
    }
    if (isStatic(url.pathname)) {
      event.respondWith(cacheFirst(event, SHELL_CACHE));
    }
  }
});
