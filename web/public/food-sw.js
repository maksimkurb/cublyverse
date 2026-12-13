// Photo cache of the cook mode (story F8-3, S): a small service worker for
// `/api/v1/images`, plain JavaScript, no Vite plugins. The file is copied
// from `web/public/` to the build root as is, so it must not import anything.
//
// Cache-first: step photos open without a network after the first opening.
// The worker only handles GET requests to the image proxy path and never
// touches anything else. Old caches are dropped on activation.

const CACHE_NAME = "food-images-v1";
const IMAGE_PATH = "/api/v1/images";

self.addEventListener("install", (event) => {
  event.waitUntil(self.skipWaiting());
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const keys = await caches.keys();
      await Promise.all(keys.filter((name) => name !== CACHE_NAME).map((name) => caches.delete(name)));
      await self.clients.claim();
    })(),
  );
});

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") {
    return;
  }
  let pathname = "";
  try {
    pathname = new URL(request.url).pathname;
  } catch {
    return;
  }
  if (pathname !== IMAGE_PATH) {
    return;
  }
  event.respondWith(
    (async () => {
      const cache = await caches.open(CACHE_NAME);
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
    })(),
  );
});
