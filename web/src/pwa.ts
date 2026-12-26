// PWA startup: registers the single root-scope service worker
// (`web/public/food-sw.js`) that keeps the app shell offline and caches cook
// photos. Tiny on purpose: it runs on the first paint of every screen.

/** Base the WebApp is served from; the Go binary mounts the build at /app/. */
export function appBase(): string {
  return import.meta.env.BASE_URL || "/app/";
}

/** URL of the service worker file, under the Vite base. */
export function serviceWorkerUrl(): string {
  return `${appBase()}food-sw.js`;
}

interface ServiceWorkerContainer {
  register: (url: string, options?: { scope?: string }) => Promise<unknown>;
}

/**
 * Registers the worker with scope "/" so it covers both the `/app/` pages and
 * the `/api/v1/images` proxy. The backend allows the wider scope with
 * `Service-Worker-Allowed: /` (`web/embed.go`). Browsers without service
 * worker support (and tests) skip it; a failure never blocks the app.
 */
export async function registerAppShell(): Promise<boolean> {
  try {
    if (typeof navigator === "undefined") {
      return false;
    }
    const container = (navigator as Navigator & { serviceWorker?: ServiceWorkerContainer }).serviceWorker;
    if (!container) {
      return false;
    }
    await container.register(serviceWorkerUrl(), { scope: "/" });
    return true;
  } catch {
    return false;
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
