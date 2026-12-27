import type { TelegramThemeParams, TelegramWebApp } from "./telegramTypes";
import type { BackButton, HapticKind, HostBridge, HostTheme } from "./types";

/** Media query for the browser colour scheme. */
const darkQuery = "(prefers-color-scheme: dark)";

/** The browser window surface the bridge touches; tests pass a fake. */
interface HostCloseWatcher {
  onclose: (() => void) | null;
  destroy(): void;
}

export interface HostWindow {
  CloseWatcher?: new () => HostCloseWatcher;
  Telegram?: { WebApp?: TelegramWebApp };
  matchMedia?: (query: string) => {
    matches: boolean;
    addEventListener?: (type: string, listener: () => void) => void;
    removeEventListener?: (type: string, listener: () => void) => void;
  };
  alert?: (message: string) => void;
  confirm?: (message: string) => boolean;
  open?: (url: string, target?: string) => unknown;
  close?: () => void;
  location?: { href: string; assign?: (url: string) => void; origin?: string };
  parent?: unknown;
  document?: {
    documentElement: {
      style: { setProperty(name: string, value: string): void };
      dataset: Record<string, string | undefined>;
    };
  };
}

/** Returns `Telegram.WebApp` when the Mini App script bootstraped. */
export function telegramWebApp(win: HostWindow): TelegramWebApp | undefined {
  return win.Telegram?.WebApp;
}

/** True when the page runs inside the Telegram Mini App. */
export function isTelegramHost(win: HostWindow): boolean {
  return Boolean(telegramWebApp(win)?.initData);
}

/** Browser colour scheme, used outside Telegram. */
export function browserTheme(win: HostWindow): HostTheme {
  return win.matchMedia?.(darkQuery).matches ? "dark" : "light";
}

/**
 * Copies Telegram theme parameters to CSS custom properties on `<html>`.
 *
 * `styles.css` switches its palette on `data-theme`; the `--tg-theme-*`
 * variables stay available for one-off tweaks.
 */
export function applyTelegramTheme(win: HostWindow, webApp: TelegramWebApp): HostTheme {
  const theme: HostTheme = webApp.colorScheme === "dark" ? "dark" : "light";
  const root = win.document?.documentElement;
  if (root) {
    root.dataset.theme = theme;
    for (const [key, value] of Object.entries(webApp.themeParams as TelegramThemeParams)) {
      if (typeof value === "string" && value !== "") {
        root.style.setProperty(`--tg-theme-${key.replaceAll("_", "-")}`, value);
      }
    }
  }
  return theme;
}

/** Telegram apps on a phone or a tablet, where the header bar costs the most. */
const mobilePlatforms = new Set(["android", "android_x", "ios"]);

/**
 * Opens the Mini App without Telegram's header bar on a phone. Telegram then
 * draws its buttons over the page, so `<html data-tg-fullscreen>` makes the
 * styles leave room for them (`--safe-top` in styles.css).
 */
function setUpFullscreen(win: HostWindow, webApp: TelegramWebApp) {
  const mark = () => {
    const root = win.document?.documentElement;
    if (!root) {
      return;
    }
    if (webApp.isFullscreen) {
      root.dataset.tgFullscreen = "";
    } else {
      delete root.dataset.tgFullscreen;
    }
  };
  webApp.onEvent("fullscreenChanged", mark);
  mark();
  // Older clients have no full screen; the SDK throws there.
  if (!webApp.isFullscreen && mobilePlatforms.has(webApp.platform ?? "") && webApp.isVersionAtLeast?.("8.0")) {
    webApp.requestFullscreen?.();
  }
}

function setDocumentTheme(win: HostWindow, theme: HostTheme) {
  const root = win.document?.documentElement;
  if (root) {
    root.dataset.theme = theme;
  }
}

function isSameOrigin(win: HostWindow, url: string): boolean {
  if (url.startsWith("/") && !url.startsWith("//")) {
    return true;
  }
  try {
    const base = win.location?.origin ?? "http://localhost";
    return new URL(url, base).origin === base;
  } catch {
    return false;
  }
}

/**
 * Telegram minimises the Mini App on a swipe down whenever the page itself is
 * not scrolled, which is always the case under an overlay: its inner scroll
 * areas do not count. The header still drags the app while swipes are off.
 */
function createSwipeHold(webApp: TelegramWebApp): () => () => void {
  let holds = 0;
  let restore = false;
  return () => {
    // Older clients have no such switch; the SDK throws there.
    if (!webApp.isVersionAtLeast?.("7.7")) {
      return () => {};
    }
    if (holds === 0) {
      restore = webApp.isVerticalSwipesEnabled !== false;
      webApp.disableVerticalSwipes?.();
    }
    holds += 1;
    let held = true;
    return () => {
      if (!held) {
        return;
      }
      held = false;
      holds -= 1;
      if (holds === 0 && restore) {
        webApp.enableVerticalSwipes?.();
      }
    };
  };
}

/**
 * The system «back» of a phone. Without it, back over an open dialog would
 * leave the screen below, or the installed app. `CloseWatcher` (Chrome on
 * Android) hears it first; browsers without it keep to the history alone. On a
 * computer it would only duplicate Escape, so it is off there.
 */
function systemBackButton(win: HostWindow): BackButton {
  const Watcher = win.matchMedia?.("(pointer: coarse)").matches ? win.CloseWatcher : undefined;
  const listeners = new Set<() => void>();
  let watcher: HostCloseWatcher | null = null;
  function watch() {
    if (!Watcher || watcher) {
      return;
    }
    const current = new Watcher();
    watcher = current;
    current.onclose = () => {
      // Hidden meanwhile, or spent: a watcher hears one «back» only.
      if (watcher !== current) {
        return;
      }
      watcher = null;
      watch();
      [...listeners].forEach((listener) => listener());
    };
  }
  return {
    show: watch,
    hide() {
      const current = watcher;
      watcher = null;
      current?.destroy();
    },
    onClick(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

/** Host bridge for a plain browser (and the Matrix widget fallback). */
export function createBrowserBridge(win: HostWindow, kind: "browser" | "matrix" = "browser"): HostBridge {
  let theme = browserTheme(win);
  const listeners = new Set<(theme: HostTheme) => void>();

  const media = win.matchMedia?.(darkQuery);
  media?.addEventListener?.("change", () => {
    theme = media.matches ? "dark" : "light";
    setDocumentTheme(win, theme);
    for (const listener of listeners) {
      listener(theme);
    }
  });

  return {
    kind,
    isTelegram: false,
    get theme() {
      return theme;
    },
    initData: "",
    init() {
      setDocumentTheme(win, theme);
    },
    onThemeChange(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    haptic() {
      // No haptics outside a messenger.
    },
    showAlert(message) {
      win.alert?.(message);
      return Promise.resolve();
    },
    showConfirm(message) {
      return Promise.resolve(win.confirm?.(message) ?? false);
    },
    openLink(url) {
      if (isSameOrigin(win, url)) {
        win.location?.assign?.(url);
        return;
      }
      const opened = win.open?.(url, "_blank");
      if (!opened && win.location?.assign) {
        win.location.assign(url);
      }
    },
    openExternal(url) {
      const opened = win.open?.(url, "_blank");
      if (!opened && win.location?.assign) {
        win.location.assign(url);
      }
    },
    close() {
      win.close?.();
    },
    holdVerticalSwipes: () => () => {},
    backButton: systemBackButton(win),
  };
}

/** Host bridge backed by the Telegram Mini App SDK. */
export function createTelegramBridge(win: HostWindow, webApp: TelegramWebApp): HostBridge {
  let theme: HostTheme = webApp.colorScheme === "dark" ? "dark" : "light";
  const listeners = new Set<(theme: HostTheme) => void>();
  webApp.onEvent("themeChanged", () => {
    theme = applyTelegramTheme(win, webApp);
    for (const listener of listeners) {
      listener(theme);
    }
  });

  return {
    kind: "telegram",
    isTelegram: true,
    get theme() {
      return theme;
    },
    initData: webApp.initData,
    init() {
      theme = applyTelegramTheme(win, webApp);
      webApp.ready();
      webApp.expand();
      setUpFullscreen(win, webApp);
    },
    onThemeChange(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    haptic(kind: HapticKind) {
      const feedback = webApp.HapticFeedback;
      if (!feedback) {
        return;
      }
      switch (kind) {
        case "selection":
          feedback.selectionChanged();
          break;
        case "success":
          feedback.notificationOccurred("success");
          break;
        case "warning":
          feedback.notificationOccurred("warning");
          break;
        case "error":
          feedback.notificationOccurred("error");
          break;
      }
    },
    showAlert(message) {
      return new Promise<void>((resolve) => {
        webApp.showAlert(message, () => resolve());
      });
    },
    showConfirm(message) {
      return new Promise<boolean>((resolve) => {
        webApp.showConfirm(message, (confirmed) => resolve(confirmed));
      });
    },
    openLink(url) {
      if (isSameOrigin(win, url)) {
        // A binding link must stay in the same webview: the next page has to
        // see `initData` of this Telegram account.
        win.location?.assign?.(url);
        return;
      }
      webApp.openLink(url);
    },
    openExternal(url) {
      // Telegram Desktop opens openLink in the system browser; this is the
      // only way to get LiveKit/WebRTC out of its restricted webview.
      webApp.openLink(url);
    },
    close() {
      webApp.close();
    },
    holdVerticalSwipes: createSwipeHold(webApp),
    backButton: {
      show() {
        webApp.BackButton?.show();
      },
      hide() {
        webApp.BackButton?.hide();
      },
      onClick(listener) {
        webApp.BackButton?.onClick(listener);
        return () => webApp.BackButton?.offClick(listener);
      },
    },
  };
}
