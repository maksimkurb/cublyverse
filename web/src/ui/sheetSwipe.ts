// Drag-to-close of the phone bottom sheet. Touch events, not pointer events:
// only a `touchmove` can stop the browser from scrolling once the finger moves.

import { useEffect, useRef } from "react";

/**
 * Which part of a sheet may be dragged to close it.
 * - `auto`: the content too, unless it holds form fields or toggles;
 * - `draft`: the content too, unless a text field holds unsent text (the chat);
 * - `header`: the top strip only.
 */
export type SheetSwipeGuard = "auto" | "draft" | "header";

/** What is known about a touch when it starts. */
export interface SwipeStart {
  /** The finger is on the top strip (handle and title row). */
  inHeader: boolean;
  /** This sheet lets its content be dragged. */
  contentCloses: boolean;
  /** Nothing inside the sheet is scrolled down. */
  atTop: boolean;
  /** An input, slider, sideways row, drawing surface or menu is under the finger. */
  excluded: boolean;
  /** Text is selected: the finger may be moving a selection handle. */
  selecting: boolean;
}

/** `claim` holds the browser's scrolling back while the direction is unclear. */
export type SwipeDecision = "pass" | "claim" | "wait" | "drag";

/** Movement before a gesture is taken for a drag, in px. */
export const SWIPE_SLOP = 6;

/** What a moving finger does: drag the sheet, or leave the gesture to the page. */
export function decideSwipe(start: SwipeStart, dx: number, dy: number): SwipeDecision {
  if (start.selecting) {
    return "pass";
  }
  if (!start.inHeader && (start.excluded || !start.contentCloses || !start.atTop)) {
    return "pass";
  }
  const downwards = dy > 0 && dy >= Math.abs(dx);
  if (Math.max(Math.abs(dx), Math.abs(dy)) < SWIPE_SLOP) {
    return downwards ? "claim" : "wait";
  }
  return downwards ? "drag" : "pass";
}

/**
 * Whether a released sheet closes: dragged far enough, or flicked down.
 * `velocity` is in px/ms, positive downwards.
 */
export function shouldCloseSheet(distance: number, velocity: number, height: number): boolean {
  if (velocity < -0.1) {
    return false; // The finger was on its way back up.
  }
  if (distance >= Math.min(height * 0.3, 180)) {
    return true;
  }
  return velocity > 0.5 && distance >= 32;
}

const FIELDS = "input, textarea, select, [contenteditable]:not([contenteditable='false'])";
const CHOICES = `${FIELDS}, [aria-pressed], [role='switch'], [role='checkbox'], [role='radio'], [role='combobox']`;
const OWN_GESTURE = `${FIELDS}, [role='slider'], [role='menu'], [role='listbox'], [data-no-sheet-swipe]`;

function holdsDraft(popup: Element): boolean {
  return Array.from(popup.querySelectorAll<HTMLTextAreaElement>("textarea, input[type='text'], input:not([type])")).some(
    (field) => field.value.trim() !== "",
  );
}

/** A sideways scroller or a surface that takes the finger itself, between the target and the sheet. */
function takesTheFinger(target: Element, popup: Element): boolean {
  for (let el: Element | null = target; el && el !== popup; el = el.parentElement) {
    const style = getComputedStyle(el);
    if (style.touchAction === "none") {
      return true;
    }
    if (el.scrollWidth > el.clientWidth + 1 && /auto|scroll/.test(style.overflowX)) {
      return true;
    }
  }
  return false;
}

/** Reads the facts of a new touch from the DOM of the sheet. */
export function readSwipeStart(popup: Element, target: Element, y: number, guard: SheetSwipeGuard): SwipeStart {
  const header = popup.querySelector(".cv-sheet__head");
  const inHeader = header !== null && (header.contains(target) || (target === popup && y <= header.getBoundingClientRect().bottom));
  const selection = window.getSelection();
  const selecting = selection !== null && !selection.isCollapsed;
  if (inHeader) {
    return { inHeader, contentCloses: false, atTop: true, excluded: false, selecting };
  }
  const contentCloses = guard === "auto" ? popup.querySelector(CHOICES) === null : guard === "draft" && !holdsDraft(popup);
  return {
    inHeader,
    contentCloses,
    // Every scroller counts, not only those under the finger: a swipe over the
    // chat head must not close a dialog that is scrolled to the middle.
    atTop: contentCloses && Array.from(popup.querySelectorAll("*")).every((el) => el.scrollTop < 1),
    excluded: contentCloses && (target.closest(OWN_GESTURE) !== null || takesTheFinger(target, popup)),
    selecting,
  };
}

/** The wide layout centres the sheet: there is nothing to pull down. */
const WIDE = "(min-width: 640px)";
const SETTLE_MS = 180;
/** How long a closed sheet has to leave before it is taken to have refused. */
const REFUSED_MS = 400;

function reducedMotion(): boolean {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches === true;
}

interface Drag {
  id: number;
  x: number;
  y: number;
  start: SwipeStart;
  dragging: boolean;
  /** Recent positions, for the speed at release. */
  trail: Array<{ y: number; t: number }>;
}

/** Makes the sheet follow the finger and calls `onClose` when it is let go far or fast enough. */
export function useSheetSwipe(
  popup: HTMLElement | null,
  backdrop: { readonly current: HTMLElement | null },
  onClose: () => void,
  guard: SheetSwipeGuard,
): void {
  const latest = useRef({ onClose, guard });
  latest.current = { onClose, guard };

  useEffect(() => {
    if (!popup) {
      return undefined;
    }
    let drag: Drag | null = null;
    let closing = false;
    let timers: number[] = [];

    const move = (offset: number, animate: boolean) => {
      popup.style.transition = animate ? "" : "none";
      popup.style.transform = offset === 0 ? "" : `translateY(${offset}px)`;
      const shade = backdrop.current;
      if (shade) {
        shade.style.transition = animate ? "" : "none";
        shade.style.opacity = offset === 0 ? "" : String(Math.max(0, 1 - offset / popup.offsetHeight));
      }
    };

    const close = () => {
      latest.current.onClose();
      // A sheet that is busy may refuse: bring it back.
      timers.push(
        window.setTimeout(() => {
          closing = false;
          move(0, true);
        }, REFUSED_MS),
      );
    };

    const release = (cancelled: boolean, t: number) => {
      const done = drag;
      drag = null;
      if (!done?.dragging) {
        return;
      }
      const last = done.trail[done.trail.length - 1]!;
      // Positions older than 100 ms say nothing: a finger held still has no speed.
      const from = done.trail.find((point) => t - point.t <= 100) ?? last;
      const velocity = last.t > from.t ? (last.y - from.y) / (last.t - from.t) : 0;
      if (cancelled || !shouldCloseSheet(last.y - done.y, velocity, popup.offsetHeight)) {
        move(0, true);
        return;
      }
      closing = true;
      if (reducedMotion()) {
        close();
        return;
      }
      popup.style.transition = `transform ${SETTLE_MS}ms ease-in`;
      popup.style.transform = `translateY(${popup.offsetHeight}px)`;
      if (backdrop.current) {
        backdrop.current.style.transition = `opacity ${SETTLE_MS}ms ease-in`;
        backdrop.current.style.opacity = "0";
      }
      timers.push(window.setTimeout(close, SETTLE_MS));
    };

    const onStart = (event: TouchEvent) => {
      const touch = event.touches[0];
      if (drag || event.touches.length > 1) {
        release(true, event.timeStamp); // A second finger: not a swipe.
        return;
      }
      if (closing || !touch || !(event.target instanceof Element) || window.matchMedia?.(WIDE).matches) {
        return;
      }
      drag = {
        id: touch.identifier,
        x: touch.clientX,
        y: touch.clientY,
        start: readSwipeStart(popup, event.target, touch.clientY, latest.current.guard),
        dragging: false,
        trail: [{ y: touch.clientY, t: event.timeStamp }],
      };
    };

    const onMove = (event: TouchEvent) => {
      const current = drag;
      const touch = current && Array.from(event.changedTouches).find((item) => item.identifier === current.id);
      if (!current || !touch) {
        return;
      }
      const dy = touch.clientY - current.y;
      if (!current.dragging) {
        const decision = decideSwipe(current.start, touch.clientX - current.x, dy);
        // A scroll the browser has already started cannot be taken over.
        if (decision === "pass" || !event.cancelable) {
          drag = null;
          return;
        }
        if (decision === "wait") {
          return;
        }
        current.dragging = decision === "drag";
      }
      if (event.cancelable) {
        event.preventDefault();
      }
      current.trail.push({ y: touch.clientY, t: event.timeStamp });
      if (current.trail.length > 8) {
        current.trail.shift();
      }
      if (current.dragging) {
        move(Math.max(0, dy), false);
      }
    };

    const onEnd = (event: TouchEvent) => release(false, event.timeStamp);
    const onCancel = (event: TouchEvent) => release(true, event.timeStamp);

    popup.addEventListener("touchstart", onStart, { passive: true });
    popup.addEventListener("touchmove", onMove, { passive: false });
    popup.addEventListener("touchend", onEnd);
    popup.addEventListener("touchcancel", onCancel);
    return () => {
      popup.removeEventListener("touchstart", onStart);
      popup.removeEventListener("touchmove", onMove);
      popup.removeEventListener("touchend", onEnd);
      popup.removeEventListener("touchcancel", onCancel);
      timers.forEach((timer) => window.clearTimeout(timer));
      timers = [];
    };
  }, [popup, backdrop]);
}
