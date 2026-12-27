import { useCallback, useSyncExternalStore } from "react";

/** From this width the navigation is a side menu (AppShell.css). */
export const WIDE_QUERY = "(min-width: 860px)";

/** Whether a media query matches, kept up to date. */
export function useMedia(query: string): boolean {
  const list = () => (typeof window.matchMedia === "function" ? window.matchMedia(query) : null);
  return useSyncExternalStore(
    useCallback(
      (onChange) => {
        const media = typeof window.matchMedia === "function" ? window.matchMedia(query) : null;
        media?.addEventListener?.("change", onChange);
        return () => media?.removeEventListener?.("change", onChange);
      },
      [query],
    ),
    () => list()?.matches ?? false,
  );
}
