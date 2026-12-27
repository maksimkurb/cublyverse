// PWA wiring: the manifest and its icons, the index.html head tags and the
// app-shell part of the shared service worker (photos are covered in
// `features/food/cook.test.ts`).

import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { afterEach, describe, expect, it, vi } from "vitest";

import { appBase, followThemeColor, registerAppShell, serviceWorkerUrl } from "./pwa";

// Vitest runs with the `web/` root as the working directory.
const webRoot = process.cwd();
const publicDir = resolve(webRoot, "public");

function readText(name: string): string {
  return readFileSync(resolve(publicDir, name), "utf8");
}

/** Width and height from the IHDR chunk of a PNG file. */
function pngSize(name: string): { width: number; height: number } {
  const bytes = readFileSync(resolve(publicDir, "icons", name));
  expect(bytes.subarray(0, 8)).toEqual(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]));
  return { width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) };
}

describe("web app manifest", () => {
  const manifest = JSON.parse(readText("manifest.webmanifest")) as {
    name: string;
    short_name: string;
    description: string;
    lang: string;
    start_url: string;
    scope: string;
    display: string;
    background_color: string;
    theme_color: string;
    icons: Array<{ src: string; sizes: string; type: string; purpose?: string }>;
  };

  it("describes an installable Russian standalone app under /app/", () => {
    expect(manifest.name).toBe("Cublyverse");
    expect(manifest.short_name).toBe("Cublyverse");
    expect(manifest.lang).toBe("ru");
    expect(manifest.description).toMatch(/[а-яё]/i);
    expect(manifest.start_url).toBe("/app/");
    expect(manifest.scope).toBe("/app/");
    expect(manifest.display).toBe("standalone");
    // Brand palette from ui/kubi/tokens.css: light canvas and the default head.
    expect(manifest.background_color).toBe("#ffffff");
    expect(manifest.theme_color).toBe("#bcc6ff");
  });

  it("lists 192 and 512 PNG icons plus a maskable one that exist on disk", () => {
    const bySize = new Map(manifest.icons.map((icon) => [icon.sizes, icon]));
    expect(bySize.get("192x192")).toMatchObject({ type: "image/png" });
    expect(bySize.get("512x512")).toMatchObject({ type: "image/png" });
    expect(manifest.icons.some((icon) => icon.purpose === "maskable")).toBe(true);

    expect(pngSize("icon-192.png")).toEqual({ width: 192, height: 192 });
    expect(pngSize("icon-512.png")).toEqual({ width: 512, height: 512 });
    expect(pngSize("icon-maskable-512.png")).toEqual({ width: 512, height: 512 });
    expect(pngSize("apple-touch-icon-180.png")).toEqual({ width: 180, height: 180 });
    expect(pngSize("favicon-32.png")).toEqual({ width: 32, height: 32 });

    for (const icon of manifest.icons) {
      expect(icon.src.startsWith("/app/icons/")).toBe(true);
    }
  });
});

describe("index.html head", () => {
  const html = readFileSync(resolve(webRoot, "index.html"), "utf8");

  it("links the manifest, theme colour and touch icons", () => {
    expect(html).toContain('rel="manifest" href="/manifest.webmanifest"');
    expect(html).toContain('name="theme-color" content="#bcc6ff"');
    expect(html).toContain('name="apple-mobile-web-app-capable" content="yes"');
    expect(html).toContain('name="apple-mobile-web-app-title" content="Cublyverse"');
    expect(html).toContain('name="mobile-web-app-capable" content="yes"');
    expect(html).toContain('rel="apple-touch-icon"');
    expect(html).toContain('rel="icon"');
  });

  it("keeps the Telegram bootstrap and font preloads", () => {
    expect(html).toContain('<script src="/vendor/telegram-web-app.js">');
    expect(html).toContain('rel="preload" href="/fonts/golos-text-cyrillic-wght-normal.woff2"');
  });
});

describe("scripts of the page", () => {
  it("come from our own origin, so another site cannot hold the page blank", () => {
    const html = readFileSync(resolve(webRoot, "index.html"), "utf8");
    const sources = [...html.matchAll(/<script[^>]*\ssrc="([^"]+)"/g)].map((match) => match[1]);
    expect(sources).toEqual(["/vendor/telegram-web-app.js", "/src/main.tsx"]);
    expect(readText("vendor/telegram-web-app.js")).toContain("window.Telegram.WebApp");
  });
});

describe("app shell service worker", () => {
  const source = readText("food-sw.js");

  it("keeps the app shell and the photo cache as separate caches", () => {
    expect(source).toContain('const SHELL_CACHE = "app-shell-v2"');
    expect(source).toContain('const IMAGE_CACHE = "food-images-v1"');
    expect(source).toContain('const APP_SHELL = "/app/"');
  });

  it("serves navigations network-first with the cached shell as fallback", () => {
    expect(source).toContain('request.mode === "navigate"');
    expect(source).toContain("cached(SHELL_CACHE, APP_SHELL)");
    expect(source).toContain("save(SHELL_CACHE, APP_SHELL, response.clone())");
  });

  it("runtime-caches only static app files and never API responses", () => {
    expect(source).toContain("/app/assets/");
    expect(source).toContain("/app/fonts/");
    expect(source).toContain("/app/icons/");
    expect(source).toContain("/app/manifest.webmanifest");
    // The API guard sits after the photo path: live data is never cached.
    expect(source).toMatch(/url\.pathname === IMAGE_PATH[\s\S]*url\.pathname\.startsWith\("\/api\/"\)/);
  });

  it("claims clients at once and drops unknown caches on activation", () => {
    expect(source).toContain("self.skipWaiting()");
    expect(source).toContain("self.clients.claim()");
    expect(source).toContain("caches.keys()");
    expect(source).toContain("caches.delete");
  });
});

describe("service worker registration", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("resolves the worker file under the app base", () => {
    expect(appBase().endsWith("/")).toBe(true);
    expect(serviceWorkerUrl().endsWith("/food-sw.js")).toBe(true);
  });

  it("registers the root scope and reports success", async () => {
    const register = vi.fn().mockResolvedValue({});
    vi.stubGlobal("navigator", { serviceWorker: { register } });

    await expect(registerAppShell()).resolves.toBe(true);
    expect(register).toHaveBeenCalledTimes(1);
    const [url, options] = register.mock.calls[0] as [string, { scope: string }];
    expect(url.endsWith("/food-sw.js")).toBe(true);
    expect(options).toEqual({ scope: "/" });
  });

  it("fails soft without service worker support", async () => {
    vi.stubGlobal("navigator", {});
    await expect(registerAppShell()).resolves.toBe(false);
  });

  it("fails soft when registration rejects", async () => {
    vi.stubGlobal("navigator", {
      serviceWorker: { register: vi.fn().mockRejectedValue(new Error("insecure scope")) },
    });
    await expect(registerAppShell()).resolves.toBe(false);
  });
});

describe("theme colour", () => {
  it("follows the head colour of the open mini-app", async () => {
    document.head.innerHTML = '<meta name="theme-color" content="#bcc6ff">';
    document.documentElement.style.setProperty("--kb-head", "#97e0c3");
    followThemeColor();
    const meta = document.querySelector('meta[name="theme-color"]');
    expect(meta).toHaveAttribute("content", "#97e0c3");

    document.documentElement.style.setProperty("--kb-head", "#ffcb3d");
    document.documentElement.dataset.app = "food";
    await vi.waitFor(() => expect(meta).toHaveAttribute("content", "#ffcb3d"));
    delete document.documentElement.dataset.app;
    document.documentElement.removeAttribute("style");
  });
});
