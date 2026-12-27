import type { KubiApp } from "./kubi/voxels";

/** The mini-app a route belongs to, used for the per-app accent tint. */
export function appOfRoute(route: string): KubiApp {
  if (route.startsWith("/food")) {
    return "food";
  }
  if (route.startsWith("/craft")) {
    return "craft";
  }
  if (route.startsWith("/health")) {
    return "health";
  }
  if (route.startsWith("/profile") || route.startsWith("/tokens")) {
    return "profile";
  }
  return "reminders";
}
