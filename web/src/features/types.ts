import type { ComponentType, LazyExoticComponent } from "react";

/** One tab inside a section. */
export interface FeatureTab<T extends string = string> {
  value: T;
  label: string;
}

/**
 * One feature screen. Adding a feature means adding
 * `web/src/features/<name>/index.ts` that exports such an object and one line in
 * `registry.ts`; the navigation and the router pick it up automatically.
 *
 * Heavy features load their screen with `React.lazy` (see `food`), so the
 * first paint only ships the registry entry; `App` renders every screen
 * inside a `Suspense` boundary.
 */
export interface FeatureScreen {
  /** Stable identifier, also used as a key. */
  id: string;
  /** Short Russian title shown in the navigation. */
  title: string;
  /** Navigation icon: an inline SVG component from `ui/icons`. */
  icon: ComponentType<{ size?: number }>;
  /** Route under `/app`, for example `/reminders`. */
  route: string;
  /** Screen component, eager or `React.lazy` for a separate chunk. */
  component: ComponentType | LazyExoticComponent<ComponentType>;
  /** Tabs of the section (`?tab=<value>`, the first one is the default): nested items of the side menu. */
  tabs?: ReadonlyArray<FeatureTab>;
}
