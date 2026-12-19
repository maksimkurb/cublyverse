import { lazy, Suspense } from "react";

import {
  reduceVoiceFabScroll,
  useVoiceFabHidden,
  VOICE_FAB_SCROLL_DELTA_PX,
  VOICE_FAB_TOP_THRESHOLD_PX,
  type VoiceFabScrollState,
} from "../../ui/fabs";
import { useAnyVoiceAvailable } from "./livekit";
import type { FoodVoiceScreen } from "./voice";

// The sheet is heavy and opens only on tap: load it on demand, like the
// link-import form, to keep the food chunk small.
const VoiceMic = lazy(() => import("./VoiceSheet").then((module) => ({ default: module.VoiceMic })));

/**
 * The voice FAB of the food shell. The shared shell entry (`ui/fabs.tsx`)
 * mounts it now; this component stays as the small standalone wrapper the
 * food tests render. Scrolling down hides it, scrolling up brings it back.
 */
export { reduceVoiceFabScroll, useVoiceFabHidden, VOICE_FAB_SCROLL_DELTA_PX, VOICE_FAB_TOP_THRESHOLD_PX };
export type { VoiceFabScrollState };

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
