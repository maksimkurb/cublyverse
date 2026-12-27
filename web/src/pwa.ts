// PWA glue that runs on the first paint of every screen.

/**
 * Removes the service worker and the caches of earlier releases: files and
 * photos live in the HTTP cache of the browser. The old worker could fill the
 * storage and then block the app from loading. `public/food-sw.js` does the
 * same for a page that does not get this far.
 */
export async function removeServiceWorker(): Promise<void> {
  try {
    const registrations = (await navigator.serviceWorker?.getRegistrations()) ?? [];
    await Promise.all(registrations.map((item) => item.unregister()));
    if (typeof caches !== "undefined") {
      const names = await caches.keys();
      await Promise.all(names.map((name) => caches.delete(name)));
    }
  } catch {
    // No access to the storage (a private window): nothing to remove either.
  }
}

/**
 * The browser and system bars take the colour of the screen head
 * (`--kb-head`), which changes with the mini-app and the theme.
 */
export function followThemeColor(doc: Document = document): void {
  const meta = doc.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (!meta || typeof MutationObserver !== "function") {
    return;
  }
  const sync = () => {
    const color = getComputedStyle(doc.documentElement).getPropertyValue("--kb-head").trim();
    if (color !== "") {
      meta.content = color;
    }
  };
  sync();
  new MutationObserver(sync).observe(doc.documentElement, { attributes: true, attributeFilter: ["data-app", "data-theme"] });
}
