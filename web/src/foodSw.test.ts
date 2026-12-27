// Behaviour of the service worker (`public/food-sw.js`) with a full or broken
// cache store: the page must still get its files.

import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it, vi } from "vitest";

const source = readFileSync(resolve(process.cwd(), "public/food-sw.js"), "utf8");
const ORIGIN = "https://verse.test";

type Handler = (event: unknown) => void;

/** Cache store with a limit on the number of entries, like a storage quota. */
class FakeCaches {
  stores = new Map<string, Map<string, Response>>();
  broken = false;
  constructor(private limit = Infinity) {}

  private size() {
    return [...this.stores.values()].reduce((sum, store) => sum + store.size, 0);
  }

  open = async (name: string) => {
    if (this.broken) {
      throw new Error("storage is broken");
    }
    const store = this.stores.get(name) ?? new Map<string, Response>();
    this.stores.set(name, store);
    const url = (key: string | { url: string }) => new URL(typeof key === "string" ? key : key.url, ORIGIN).href;
    return {
      match: async (key: string | { url: string }) => store.get(url(key))?.clone(),
      put: async (key: string | { url: string }, response: Response) => {
        if (!store.has(url(key)) && this.size() >= this.limit) {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        }
        store.set(url(key), response);
      },
      keys: async () => [...store.keys()].map((href) => ({ url: href })),
      delete: async (key: { url: string }) => store.delete(url(key)),
    };
  };
  keys = async () => [...this.stores.keys()];
  delete = async (name: string) => this.stores.delete(name);

  fill(name: string, prefix: string, count: number) {
    const store = this.stores.get(name) ?? new Map<string, Response>();
    this.stores.set(name, store);
    for (let i = 0; i < count; i += 1) {
      store.set(`${ORIGIN}${prefix}${i}`, new Response("old"));
    }
  }
}

function startWorker(caches: FakeCaches, fetchImpl: () => Promise<unknown>) {
  const handlers = new Map<string, Handler>();
  const self = {
    addEventListener: (type: string, handler: Handler) => handlers.set(type, handler),
    location: { origin: ORIGIN },
    skipWaiting: async () => undefined,
    clients: { claim: vi.fn(async () => undefined) },
  };
  new Function("self", "caches", "fetch", source)(self, caches, fetchImpl);

  /** Fires an event; resolves with the response after the background work. */
  return async (type: string, path = "/", mode = "cors") => {
    const work: Array<Promise<unknown>> = [];
    let answer: Promise<Response> | undefined;
    handlers.get(type)?.({
      request: { method: "GET", url: ORIGIN + path, mode, destination: "" },
      waitUntil: (promise: Promise<unknown>) => work.push(promise),
      respondWith: (promise: Promise<Response>) => {
        answer = promise;
      },
    });
    const response = await answer;
    await Promise.all(work);
    return { response, claim: self.clients.claim };
  };
}

/** A network response; the real one carries its URL, a constructed one does not. */
const network = (path: string, body: string) => async () => {
  const response = new Response(body);
  Object.defineProperty(response, "url", { value: ORIGIN + path });
  return response;
};

const SCRIPT = "/app/assets/index-new.js";

describe("service worker with a full storage", () => {
  it("serves a new build file and drops the photos to make room for it", async () => {
    const caches = new FakeCaches(400);
    caches.fill("food-images-v1", "/api/v1/images?u=", 400);
    const fire = startWorker(caches, network(SCRIPT, "bundle"));

    const { response } = await fire("fetch", SCRIPT);
    expect(await response?.text()).toBe("bundle");
    expect(caches.stores.has("food-images-v1")).toBe(false);
    expect(caches.stores.get("app-shell-v2")?.has(ORIGIN + SCRIPT)).toBe(true);
  });

  it.each([
    ["a build file", SCRIPT, "cors"],
    ["a photo", "/api/v1/images?u=1", "cors"],
    ["a page", "/app/", "navigate"],
  ])("serves %s when nothing can be stored at all", async (_name, path, mode) => {
    const fire = startWorker(new FakeCaches(0), network(path, "fresh"));
    expect(await (await fire("fetch", path, mode)).response?.text()).toBe("fresh");

    const broken = new FakeCaches();
    broken.broken = true;
    const fireBroken = startWorker(broken, network(path, "fresh"));
    expect(await (await fireBroken("fetch", path, mode)).response?.text()).toBe("fresh");
  });
});

describe("service worker limits", () => {
  it("keeps the newest 250 photos, also those of an older worker", async () => {
    const caches = new FakeCaches();
    caches.fill("food-images-v1", "/api/v1/images?u=", 640);
    const fire = startWorker(caches, network("/api/v1/images?u=new", "photo"));

    const { claim } = await fire("activate");
    expect(claim).toHaveBeenCalled();

    await fire("fetch", "/api/v1/images?u=new");
    const photos = [...(caches.stores.get("food-images-v1")?.keys() ?? [])];
    expect(photos).toHaveLength(250);
    expect(photos.at(-1)).toContain("u=new");
  });

  it("drops build files of past releases but not the page and the fonts", async () => {
    const caches = new FakeCaches();
    caches.fill("app-shell-v2", "/app/", 1);
    caches.fill("app-shell-v2", "/app/fonts/", 3);
    caches.fill("app-shell-v2", "/app/assets/", 60);
    await startWorker(caches, network(SCRIPT, "bundle"))("fetch", SCRIPT);
    const files = [...(caches.stores.get("app-shell-v2")?.keys() ?? [])];
    expect(files.filter((url) => url.includes("/assets/"))).toHaveLength(40);
    expect(files.filter((url) => url.includes("/fonts/"))).toHaveLength(3);
    expect(files).toContain(ORIGIN + SCRIPT);
  });

  it("opens the saved page without a network", async () => {
    const caches = new FakeCaches();
    await startWorker(caches, network("/app/", "page"))("fetch", "/app/", "navigate");
    const offline = startWorker(caches, async () => {
      throw new TypeError("offline");
    });
    expect(await (await offline("fetch", "/app/food", "navigate")).response?.text()).toBe("page");
  });
});
