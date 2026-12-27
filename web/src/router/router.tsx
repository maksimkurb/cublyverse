import { useEffect, useSyncExternalStore, type AnchorHTMLAttributes, type ReactNode } from "react";

/**
 * Tiny history router under the `/app/` base.
 *
 * The Go binary already serves `index.html` for any `/app/*` path, so real URLs
 * work on reload and on a deep link. History routing (instead of a hash) also
 * keeps Telegram's own bootstrap fragment (`#tgWebAppData=…`) untouched, which a
 * Mini App reload needs.
 */

const BASE = "/app";
const HOME_ROUTE = "/";
const NAVIGATE_EVENT = "cv:navigate";

function readRoute(): string {
  const path = window.location.pathname;
  if (path === BASE || path === `${BASE}/`) {
    return HOME_ROUTE;
  }
  if (path.startsWith(`${BASE}/`)) {
    const route = path.slice(BASE.length) || HOME_ROUTE;
    return route.length > 1 && route.endsWith("/") ? route.slice(0, -1) : route;
  }
  return HOME_ROUTE;
}

/** Scroll offsets by route and query, restored on back/forward navigation. */
const scrollByRoute = new Map<string, number>();

function scrollKey(): string {
  return readRoute() + window.location.search;
}

function scrollToY(y: number): void {
  window.scrollTo(0, y);
}

function subscribe(listener: () => void): () => void {
  function onPopState() {
    listener();
    const y = scrollByRoute.get(scrollKey()) ?? 0;
    // After the new screen paints, its height can take the restored offset.
    requestAnimationFrame(() => scrollToY(y));
  }
  window.addEventListener("popstate", onPopState);
  window.addEventListener(NAVIGATE_EVENT, listener);
  return () => {
    window.removeEventListener("popstate", onPopState);
    window.removeEventListener(NAVIGATE_EVENT, listener);
  };
}

/** Current route, for example `/` or `/reminders`. */
export function useRoute(): string {
  return useSyncExternalStore(subscribe, readRoute, () => HOME_ROUTE);
}

/** A query parameter of the current address, for example `tab` of `/craft?tab=purchases`. */
export function useQueryParam(name: string): string | null {
  return useSyncExternalStore(
    subscribe,
    () => new URLSearchParams(window.location.search).get(name),
    () => null,
  );
}

/**
 * Sets (or, with `null`, removes) one query parameter of the current address
 * and keeps the others. `replace` rewrites the current history entry instead
 * of adding one, which suits tabs.
 */
export function setQueryParam(name: string, value: string | null, replace = false): void {
  const params = new URLSearchParams(window.location.search);
  if (value === null) {
    params.delete(name);
  } else {
    params.set(name, value);
  }
  const query = params.toString();
  const url = `${window.location.pathname}${query === "" ? "" : `?${query}`}${window.location.hash}`;
  if (replace) {
    window.history.replaceState(window.history.state, "", url);
  } else {
    window.history.pushState(null, "", url);
  }
  window.dispatchEvent(new Event(NAVIGATE_EVENT));
}

interface EntryState {
  /** The route this entry was opened from. */
  from?: string;
  /** How many nested screens of the same route are open. */
  nested?: number;
}

function entryState(): EntryState {
  return (window.history.state as EntryState | null) ?? {};
}

function queryUrl(change: (params: URLSearchParams) => void): string {
  const params = new URLSearchParams(window.location.search);
  change(params);
  const query = params.toString();
  return `${window.location.pathname}${query === "" ? "" : `?${query}`}${window.location.hash}`;
}

/** Opens a screen nested in the current route, kept in the query: «back» closes it. */
export function openNested(params: Record<string, string>): void {
  scrollByRoute.set(scrollKey(), window.scrollY);
  const url = queryUrl((query) => Object.entries(params).forEach(([name, value]) => query.set(name, value)));
  window.history.pushState({ nested: (entryState().nested ?? 0) + 1 } satisfies EntryState, "", url);
  window.dispatchEvent(new Event(NAVIGATE_EVENT));
}

/**
 * Closes `steps` nested screens and their query parameters. A screen opened by
 * a link has nothing to go back to: its parameters are dropped. `done`: the
 * work is finished, so it does not return to the route it was started from.
 */
export function closeNested(names: string[], { steps = 1, done = false } = {}): void {
  const { nested = 0, from } = entryState();
  if (nested >= steps) {
    window.history.go(-steps);
    return;
  }
  if (from !== undefined && !done) {
    window.history.back();
    return;
  }
  window.history.replaceState(null, "", queryUrl((query) => names.forEach((name) => query.delete(name))));
  window.dispatchEvent(new Event(NAVIGATE_EVENT));
}

/** Navigates to a route by pushing a browser history entry. */
export function navigate(route: string): void {
  const target = route.startsWith("/") ? route : `/${route}`;
  const current = readRoute();
  if (current + window.location.search === target) {
    return;
  }
  scrollByRoute.set(scrollKey(), window.scrollY);
  window.history.pushState({ from: current }, "", `${BASE}${target === "/" ? "/" : target}`);
  // pushState does not fire popstate, so tell the router that it changed.
  window.dispatchEvent(new Event(NAVIGATE_EVENT));
  // Forward navigation starts at the top; only back/forward restores.
  scrollToY(0);
}

/**
 * Closes a nested screen. Opened from `route`, it goes back in the history, so
 * the scroll offset returns too; opened by a link, it navigates there.
 */
export function navigateBack(route: string): void {
  if (entryState().from === route) {
    window.history.back();
    return;
  }
  navigate(route);
}

/** Props of an in-app link. */
export interface LinkProps extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  to: string;
  children: ReactNode;
}

/** Anchor that keeps the page alive: it navigates through history. */
export function Link({ to, children, onClick, ...rest }: LinkProps) {
  return (
    <a
      href={`${BASE}${to}`}
      onClick={(event) => {
        onClick?.(event);
        if (!event.defaultPrevented && event.button === 0 && !event.metaKey && !event.ctrlKey) {
          event.preventDefault();
          navigate(to);
        }
      }}
      {...rest}
    >
      {children}
    </a>
  );
}

/** Sets `document.title` while a screen is mounted. */
export function usePageTitle(title: string): void {
  useEffect(() => {
    document.title = title;
  }, [title]);
}
