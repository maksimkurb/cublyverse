import { useEffect, useRef, useState, type CSSProperties, type PointerEvent, type ReactNode } from "react";

/** How far a row has to travel left (px) before the release deletes it. */
export const SWIPE_DELETE_THRESHOLD_PX = 96;
const MAX_PULL_PX = 144;

interface DragState {
  pointerId: number;
  x: number;
  y: number;
  axis: "x" | "y" | null;
}

export interface SwipeToDeleteRowProps {
  children: ReactNode;
  /** Delete action run when the row is swiped far enough to the left. */
  onDelete: () => void;
  /** Accessible description of the deletion, for tests and screen readers. */
  deleteLabel: string;
  disabled?: boolean;
  threshold?: number;
}

/**
 * List row with swipe-right-to-left deletion. Vertical movement stays with
 * the page scroll (`touch-action: pan-y`); a horizontal gesture locks the axis
 * and drags the row left over a red «Удалить» strip. Releasing past the
 * threshold deletes immediately, a shorter swipe snaps back.
 */
export function SwipeToDeleteRow({
  children,
  onDelete,
  deleteLabel,
  disabled = false,
  threshold = SWIPE_DELETE_THRESHOLD_PX,
}: SwipeToDeleteRowProps) {
  const [offset, setOffset] = useState(0);
  const [dragging, setDragging] = useState(false);
  const drag = useRef<DragState | null>(null);
  const offsetRef = useRef(0);
  const suppressClick = useRef(false);
  const resetTimer = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (resetTimer.current !== null) {
        window.clearTimeout(resetTimer.current);
      }
    };
  }, []);

  function begin(e: PointerEvent<HTMLLIElement>) {
    if (disabled || e.isPrimary === false || (e.pointerType === "mouse" && e.button !== 0)) {
      return;
    }
    if (resetTimer.current !== null) {
      window.clearTimeout(resetTimer.current);
      resetTimer.current = null;
    }
    drag.current = { pointerId: e.pointerId, x: e.clientX, y: e.clientY, axis: null };
    suppressClick.current = false;
  }

  function move(e: PointerEvent<HTMLLIElement>) {
    const d = drag.current;
    if (!d || d.pointerId !== e.pointerId) {
      return;
    }
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (d.axis === null) {
      if (Math.abs(dx) < 8 && Math.abs(dy) < 8) {
        return;
      }
      if (Math.abs(dy) >= Math.abs(dx)) {
        d.axis = "y";
        return;
      }
      d.axis = "x";
      setDragging(true);
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {
        // Pointer capture is unavailable in jsdom and some old WebViews.
      }
    }
    if (d.axis !== "x") {
      return;
    }
    if (dx < 0) {
      suppressClick.current = true;
    }
    const next = Math.max(-MAX_PULL_PX, Math.min(0, dx));
    offsetRef.current = next;
    setOffset(next);
  }

  function finish(e: PointerEvent<HTMLLIElement>) {
    const d = drag.current;
    if (!d || d.pointerId !== e.pointerId) {
      return;
    }
    drag.current = null;
    setDragging(false);
    if (d.axis === "x") {
      try {
        e.currentTarget.releasePointerCapture(e.pointerId);
      } catch {
        // Already released / not captured.
      }
    }
    if (d.axis === "x" && offsetRef.current <= -threshold && !disabled) {
      offsetRef.current = -MAX_PULL_PX;
      setOffset(-MAX_PULL_PX);
      // If the delete request fails, the row comes back instead of staying
      // hidden off-screen; on success the list unmounts it first.
      resetTimer.current = window.setTimeout(() => {
        resetTimer.current = null;
        if (drag.current === null) {
          offsetRef.current = 0;
          setOffset(0);
        }
      }, 700);
      onDelete();
      return;
    }
    offsetRef.current = 0;
    setOffset(0);
  }

  function cancel(e: PointerEvent<HTMLLIElement>) {
    const d = drag.current;
    if (!d || d.pointerId !== e.pointerId) {
      return;
    }
    drag.current = null;
    setDragging(false);
    offsetRef.current = 0;
    setOffset(0);
  }

  const armed = offset <= -threshold;
  const style = { transform: `translateX(${offset}px)` } as CSSProperties;

  return (
    <li
      className={`cv-swipe-row${dragging ? " is-dragging" : ""}${armed ? " is-armed" : ""}`}
      onPointerDown={begin}
      onPointerMove={move}
      onPointerUp={finish}
      onPointerCancel={cancel}
      onClickCapture={(event) => {
        if (suppressClick.current) {
          event.preventDefault();
          event.stopPropagation();
          suppressClick.current = false;
        }
      }}
      data-delete-label={deleteLabel}
    >
      <span className="cv-swipe-row__action" aria-hidden="true">
        Удалить
      </span>
      <div className="cv-swipe-row__content" style={style}>
        {children}
      </div>
    </li>
  );
}
