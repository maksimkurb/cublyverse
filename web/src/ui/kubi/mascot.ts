import { useSyncExternalStore } from "react";

import { MASCOTS, type Mascot } from "./voxels";

/**
 * Whose shape Kubi takes. The choice belongs to the user (`Me.mascot`); the copy
 * in localStorage only keeps the sign-in screen from starting with another one.
 */

export const DEFAULT_MASCOT: Mascot = "cat";

/** In the order they are offered. */
export const MASCOT_NAMES: Record<Mascot, string> = {
  cat: "Котик",
  cube: "Кубик",
  bunny: "Зайчик",
  bear: "Мишка",
  frog: "Лягушка",
  chick: "Цыплёнок",
};

const STORAGE_KEY = "cv:mascot";
const listeners = new Set<() => void>();

function stored(): Mascot {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY);
    return MASCOTS.find((mascot) => mascot === value) ?? DEFAULT_MASCOT;
  } catch {
    return DEFAULT_MASCOT;
  }
}

let current: Mascot | undefined;
const read = (): Mascot => (current ??= stored());

/** Dresses every Kubi on the page. */
export function setMascot(mascot: Mascot | null): void {
  const next = mascot ?? DEFAULT_MASCOT;
  if (next === read()) {
    return;
  }
  current = next;
  try {
    window.localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // Storage is off: the choice still comes with the profile.
  }
  for (const listener of listeners) {
    listener();
  }
}

export function useMascot(): Mascot {
  return useSyncExternalStore((listener) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  }, read);
}
