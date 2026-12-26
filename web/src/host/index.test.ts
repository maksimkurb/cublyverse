import { describe, expect, it } from "vitest";

import { createHostBridge, detectHostKind, widgetParams, type DetectWindow } from "./index";
import type { TelegramWebApp } from "./telegramTypes";

function windowWith(overrides: Partial<DetectWindow>): DetectWindow {
  return {
    location: { href: "https://example.com/app/", hash: "", search: "", origin: "https://example.com" },
    parent: null,
    ...overrides,
  };
}

function telegramApp(overrides: Partial<TelegramWebApp> = {}): TelegramWebApp {
  return {
    initData: "query_id=1&hash=abc",
    colorScheme: "dark",
    themeParams: { bg_color: "#212121", text_color: "#ffffff" },
    ready: () => {},
    expand: () => {},
    close: () => {},
    openLink: () => {},
    showAlert: (_message, callback) => callback?.(),
    showConfirm: (_message, callback) => callback?.(true),
    onEvent: () => {},
    offEvent: () => {},
    ...overrides,
  };
}

describe("host detection", () => {
  it("detects the Telegram Mini App", () => {
    const win = windowWith({ Telegram: { WebApp: telegramApp() } });
    expect(detectHostKind(win)).toBe("telegram");
    expect(createHostBridge(win).isTelegram).toBe(true);
  });

  it("detects an embedded Matrix widget", () => {
    const win = windowWith({
      parent: {},
      location: {
        href: "https://example.com/app/#?widgetId=w-1&userId=@alice:example.com",
        hash: "#?widgetId=w-1&userId=@alice:example.com",
        search: "",
        origin: "https://example.com",
      },
    });
    expect(detectHostKind(win)).toBe("matrix");
    expect(widgetParams(win.location ?? {}).get("widgetId")).toBe("w-1");
    // The Matrix path is a documented stub: it behaves like a browser.
    expect(createHostBridge(win).isTelegram).toBe(false);
  });

  it("falls back to the browser", () => {
    expect(detectHostKind(windowWith({}))).toBe("browser");
  });
});

describe("Telegram bridge", () => {
  it("applies theme variables and haptics", () => {
    const properties = new Map<string, string>();
    const dataset: Record<string, string | undefined> = {};
    let selectionChanged = 0;
    const webApp = telegramApp({
      HapticFeedback: {
        selectionChanged: () => {
          selectionChanged += 1;
        },
        impactOccurred: () => {},
        notificationOccurred: () => {},
      },
    });
    const win = windowWith({
      Telegram: { WebApp: webApp },
      document: {
        documentElement: {
          style: { setProperty: (name, value) => properties.set(name, value) },
          dataset,
        },
      },
    });

    const host = createHostBridge(win);
    host.init();
    host.haptic("selection");

    expect(host.theme).toBe("dark");
    expect(dataset.theme).toBe("dark");
    expect(properties.get("--tg-theme-bg-color")).toBe("#212121");
    expect(selectionChanged).toBe(1);
  });

  describe("full screen", () => {
    function open(overrides: Partial<TelegramWebApp>) {
      const dataset: Record<string, string | undefined> = {};
      const handlers = new Map<string, () => void>();
      let requests = 0;
      const webApp = telegramApp({
        platform: "ios",
        isVersionAtLeast: () => true,
        isFullscreen: false,
        requestFullscreen: () => {
          requests += 1;
        },
        onEvent: (event, handler) => handlers.set(event, handler),
        ...overrides,
      });
      const win = windowWith({
        Telegram: { WebApp: webApp },
        document: { documentElement: { style: { setProperty: () => {} }, dataset } },
      });
      createHostBridge(win).init();
      return { dataset, requests: () => requests, webApp, change: () => handlers.get("fullscreenChanged")?.() };
    }

    it.each([
      ["a phone", {}, 1],
      ["a computer", { platform: "tdesktop" }, 0],
      ["an old client", { isVersionAtLeast: () => false }, 0],
      ["an app that is already full screen", { isFullscreen: true }, 0],
    ])("requests it as needed on %s", (_name, overrides, expected) => {
      expect(open(overrides).requests()).toBe(expected);
    });

    it("marks the page only while Telegram shows it full screen", () => {
      const app = open({});
      expect("tgFullscreen" in app.dataset).toBe(false);
      app.webApp.isFullscreen = true;
      app.change();
      expect("tgFullscreen" in app.dataset).toBe(true);
      app.webApp.isFullscreen = false;
      app.change();
      expect("tgFullscreen" in app.dataset).toBe(false);
    });
  });

  it("opens external links through Telegram even for the same origin", () => {
    const opened: string[] = [];
    const webApp = telegramApp({
      openLink: (url) => {
        opened.push(url);
      },
    });
    const win = windowWith({
      Telegram: { WebApp: webApp },
      location: { href: "https://example.com/app/food", hash: "", search: "", origin: "https://example.com" },
    });
    const host = createHostBridge(win);
    host.openExternal("https://example.com/app/food");
    expect(opened).toEqual(["https://example.com/app/food"]);
  });
});

describe("Telegram vertical swipes", () => {
  function swipes(version: string, enabled = true) {
    const calls: string[] = [];
    const webApp = telegramApp({
      isVersionAtLeast: (wanted) => Number(version) >= Number(wanted),
      isVerticalSwipesEnabled: enabled,
      disableVerticalSwipes: () => calls.push("off"),
      enableVerticalSwipes: () => calls.push("on"),
    });
    return { calls, host: createHostBridge(windowWith({ Telegram: { WebApp: webApp } })) };
  }

  it("turns them off for the first hold and back on after the last", () => {
    const { calls, host } = swipes("9.0");
    const first = host.holdVerticalSwipes();
    const second = host.holdVerticalSwipes();
    first();
    first(); // A repeated release does not count twice.
    expect(calls).toEqual(["off"]);
    second();
    expect(calls).toEqual(["off", "on"]);
  });

  it("does not turn on swipes that were off before", () => {
    const { calls, host } = swipes("9.0", false);
    host.holdVerticalSwipes()();
    expect(calls).toEqual(["off"]);
  });

  it("leaves old clients alone", () => {
    const { calls, host } = swipes("7.6");
    host.holdVerticalSwipes()();
    expect(calls).toEqual([]);
  });
});
