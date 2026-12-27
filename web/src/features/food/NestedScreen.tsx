import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

/**
 * A screen opened over another one: it starts from its top and takes the
 * focus; closing it returns the page and the focus to where they were.
 */
export function NestedScreen({ children }: { children: ReactNode }) {
  // Read while the screen below still stands: once it is hidden the page is
  // short and the offset is lost.
  const [from] = useState(() => ({ y: window.scrollY, focus: document.activeElement }));
  const root = useRef<HTMLDivElement>(null);
  const frame = useRef(0);
  useLayoutEffect(() => {
    cancelAnimationFrame(frame.current); // Strict mode runs the effect twice.
    window.scrollTo(0, 0);
    if (!root.current?.contains(document.activeElement)) {
      root.current?.focus({ preventScroll: true });
    }
    return () => {
      // After the screen below is drawn: until then the page may be too short.
      frame.current = requestAnimationFrame(() => {
        window.scrollTo(0, from.y);
        if (from.focus instanceof HTMLElement && from.focus.isConnected) {
          from.focus.focus({ preventScroll: true });
        }
      });
    };
  }, [from]);
  return (
    <div ref={root} tabIndex={-1} className="food-nested">
      {children}
    </div>
  );
}
