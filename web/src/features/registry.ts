import type { Me } from "../api/client";
import type { FeatureScreen } from "./types";
import { craftFeature } from "./craft";
import { foodFeature } from "./food";
import { healthFeature } from "./health";
import { remindersFeature } from "./reminders";

/**
 * Feature registry.
 *
 * Adding a feature screen is: create `web/src/features/<name>/index.ts` that
 * exports a `FeatureScreen`, then add it to this array. The navigation lists
 * it and the router renders its `component` on its `route`; no other file
 * changes. Its `id` is also an item of the API enum `Module`, so a user can hide
 * it from the menu.
 */
export const features: FeatureScreen[] = [remindersFeature, craftFeature, foodFeature, healthFeature];

/** The features the user keeps in the menu; hidden ones still open by a link. */
export function visibleFeatures(user: Pick<Me, "disabled_modules"> | null): FeatureScreen[] {
  const hidden = new Set<string>(user?.disabled_modules ?? []);
  return features.filter((feature) => !hidden.has(feature.id));
}

/** The route a bare `/app/` opens: the first visible feature, or the profile without any. */
export function homeRouteFor(user: Pick<Me, "disabled_modules"> | null): string {
  return visibleFeatures(user)[0]?.route ?? "/profile";
}
