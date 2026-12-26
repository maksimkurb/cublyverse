// The coloured head never rests half collapsed: when the finger is off the
// screen and the page stops between the two states, it scrolls on to one.
// Not CSS scroll snapping: that also re-snaps when data arrives and pulls at
// the list right below the head.

/** Quiet time after the last scroll event that means the page has stopped. */
const SETTLE_MS = 90;
/** Moving this far (px, or a quarter of the way when shorter) is meant to change the state. */
const INTENT_PX = 80;
const INTENT_SHARE = 0.25;
/** Closer than this to an end counts as being there: scroll offsets are fractional. */
const AT_REST = 1.5;

export type HeroRest = "open" | "collapsed";

export interface HeroPosition {
  /** How far the page is scrolled from the open state, px. */
  scrolled: number;
  /** The scroll that collapses the head, px. */
  travel: number;
  /** How far the page can be scrolled from the open state, px. */
  reach: number;
  /** The whole head is visible in the open state; otherwise it is read by scrolling. */
  fits: boolean;
}

/** The state the head is in, or null between the two. */
export function heroRest({ scrolled, travel }: HeroPosition): HeroRest | null {
  if (scrolled <= AT_REST) {
    return "open";
  }
  return scrolled >= travel - AT_REST ? "collapsed" : null;
}

/** Where a page that stopped half way goes; null when it stays. `from` is the last state the head rested in. */
export function heroSnap(at: HeroPosition, from: HeroRest): HeroRest | null {
  if (!at.fits || heroRest(at) !== null) {
    return null;
  }
  if (at.reach < at.travel - AT_REST) {
    return "open"; // A short page cannot collapse the head.
  }
  const intent = Math.min(INTENT_PX, at.travel * INTENT_SHARE);
  if (from === "open") {
    return at.scrolled >= intent ? "collapsed" : "open";
  }
  return at.travel - at.scrolled >= intent ? "open" : "collapsed";
}

const FIELDS = "input, textarea, select, [contenteditable]:not([contenteditable='false'])";

/** Watches the window scroll; returns the cleanup. */
export function attachHeroSnap(measure: () => HeroPosition | null, reducedMotion: () => boolean): () => void {
  let from: HeroRest = "open";
  let touching = false;
  // Only a scroll made by a finger or a wheel is finished for the user, not
  // one made by the keyboard or by the app.
  let byHand = false;
  let moved = false;
  let timer = 0;

  const note = () => {
    const at = measure();
    const rest = at && heroRest(at);
    if (rest) {
      from = rest;
    }
  };

  const settle = () => {
    timer = 0;
    const at = measure();
    if (touching || !byHand || !moved || !at || document.activeElement?.matches(FIELDS)) {
      return;
    }
    moved = false;
    const to = heroSnap(at, from);
    if (to) {
      window.scrollTo({
        top: window.scrollY - at.scrolled + (to === "open" ? 0 : at.travel),
        behavior: reducedMotion() ? "auto" : "smooth",
      });
    }
  };

  const wait = () => {
    window.clearTimeout(timer);
    timer = window.setTimeout(settle, SETTLE_MS);
  };

  const onScroll = () => {
    moved = true;
    note();
    wait();
  };
  const onTouch = (event: TouchEvent) => {
    touching = event.touches.length > 0;
    byHand = true;
    if (!touching) {
      wait(); // A finger that stopped first and was lifted later scrolls no more.
    }
  };
  const onWheel = () => {
    byHand = true;
  };
  const onKey = () => {
    byHand = false;
  };

  note();
  const passive = { passive: true } as const;
  window.addEventListener("scroll", onScroll, passive);
  window.addEventListener("touchstart", onTouch, passive);
  window.addEventListener("touchend", onTouch, passive);
  window.addEventListener("touchcancel", onTouch, passive);
  window.addEventListener("wheel", onWheel, passive);
  window.addEventListener("keydown", onKey);
  return () => {
    window.clearTimeout(timer);
    window.removeEventListener("scroll", onScroll);
    window.removeEventListener("touchstart", onTouch);
    window.removeEventListener("touchend", onTouch);
    window.removeEventListener("touchcancel", onTouch);
    window.removeEventListener("wheel", onWheel);
    window.removeEventListener("keydown", onKey);
  };
}
