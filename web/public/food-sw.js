// Removes the service worker of earlier releases. The app relies on the HTTP
// cache of the browser (`Cache-Control` in `web/embed.go` and
// `internal/imageproxy`) and registers no worker.
//
// The file must stay: a browser that still has the old worker re-reads this
// address on its next visit, and only a new worker can replace the old one. It
// has no `fetch` handler, so every request goes to the network as usual.

self.addEventListener("install", () => {
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      await self.registration.unregister();
      const names = await caches.keys();
      await Promise.all(names.map((name) => caches.delete(name)));
    })(),
  );
});
