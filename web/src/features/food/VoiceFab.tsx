import { lazy, Suspense, useEffect, useRef, useState } from "react";

import { useAnyVoiceAvailable } from "./livekit";
import type { FoodVoiceScreen } from "./voice";

// The sheet is heavy and opens only on tap: load it on demand, like the
// link-import form, to keep the food chunk small.
const VoiceMic = lazy(() => import("./VoiceSheet").then((module) => ({ default: module.VoiceMic })));

/**
 * The one voice button of the food shell (spec 1.1/7): a round FAB in the
 * bottom-right corner above the tab bar, in the same place on every food
 * screen except settings and cooking mode (the cook screen is a fixed
 * overlay above the FAB layer, so it covers the button while open; sheets
 * do the same). Scrolling down hides it, scrolling up brings it back, and
 * at the top of the page it is always visible.
 *
 * The FAB is mounted by `FoodScreen`, which passes the current screen and
 * week; the sheet itself is `VoiceSheet` behind `VoiceMic`, unchanged.
 */

/** Distance from the page top within which the FAB is always shown. */
export const VOICE_FAB_TOP_THRESHOLD_PX = 48;

/** Scroll travel from the anchor before the visibility flips. */
export const VOICE_FAB_SCROLL_DELTA_PX = 8;

export interface VoiceFabScrollState {
  hidden: boolean;
  /** Scroll position the current visibility was decided at. */
  anchorY: number;
}

/**
 * Pure scroll-hide reducer: near the top the FAB shows; moving down past
 * the delta from the anchor hides it; moving up past the delta shows it
 * again. Small jitters between the two keep the previous state.
 */
export function reduceVoiceFabScroll(state: VoiceFabScrollState, scrollY: number): VoiceFabScrollState {
  const y = Math.max(0, scrollY);
  if (y <= VOICE_FAB_TOP_THRESHOLD_PX) {
    return { hidden: false, anchorY: y };
  }
  if (y - state.anchorY > VOICE_FAB_SCROLL_DELTA_PX) {
    return { hidden: true, anchorY: y };
  }
  if (state.anchorY - y > VOICE_FAB_SCROLL_DELTA_PX) {
    return { hidden: false, anchorY: y };
  }
  return state;
}

/**
 * Tracks the shell FAB visibility from the window scroll position. Shared by
 * the voice mic and the receipt-scan FAB so they hide and return together.
 */
export function useVoiceFabHidden(): boolean {
  const [state, setState] = useState<VoiceFabScrollState>(() => ({
    hidden: false,
    anchorY: typeof window === "undefined" ? 0 : window.scrollY,
  }));
  const stateRef = useRef(state);
  stateRef.current = state;

  useEffect(() => {
    function onScroll() {
      const next = reduceVoiceFabScroll(stateRef.current, window.scrollY);
      stateRef.current = next;
      setState(next);
    }
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);

  return state.hidden;
}

/**
 * Shell-mounted voice FAB. Renders nothing while voice is unavailable, so
 * food screens without the feature keep their layout (and the toast offset
 * keyed on the FAB in CSS does not apply).
 */
export function VoiceFab({
  workspaceId,
  screen,
  week,
}: {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
}) {
  const available = useAnyVoiceAvailable();
  const hidden = useVoiceFabHidden();
  if (!available) {
    return null;
  }
  return (
    <div className="food-voice-fab">
      <Suspense fallback={null}>
        <VoiceMic workspaceId={workspaceId} screen={screen} week={week} variant="fab" hidden={hidden} />
      </Suspense>
    </div>
  );
}
