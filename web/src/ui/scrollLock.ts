import { useEffect } from "react";

let locks = 0;
let saved: { html: string; body: string } | null = null;

/**
 * Freezes the page behind a full-screen overlay for as long as it is mounted,
 * so only the overlay's own scroll area moves. Locks nest: the page is freed
 * when the last overlay closes.
 */
export function useScrollLock(active = true): void {
  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const html = document.documentElement;
    const body = document.body;
    if (locks === 0) {
      saved = { html: html.style.overflow, body: body.style.overflow };
      html.style.overflow = "hidden";
      body.style.overflow = "hidden";
    }
    locks += 1;
    return () => {
      locks -= 1;
      if (locks === 0 && saved) {
        html.style.overflow = saved.html;
        body.style.overflow = saved.body;
        saved = null;
      }
    };
  }, [active]);
}
