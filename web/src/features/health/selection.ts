import { useEffect, useSyncExternalStore } from "react";

import type { HealthDiary } from "../../api/client";
import { setQueryParam, useQueryParam } from "../../router/router";
import { useHealthDiaries } from "./data";

/** The chosen diary lives as long as the page: every visit starts with the own one. */
let chosen: string | null = null;
const listeners = new Set<() => void>();

export function selectDiary(ownerId: string | null) {
  chosen = ownerId;
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** The diary on the screen; the own one when the chosen is closed or unknown. */
export function useCurrentDiary() {
  const query = useHealthDiaries();
  const linked = useQueryParam("diary");
  // The button in the bot's message opens the diary it speaks about.
  useEffect(() => {
    if (linked) {
      selectDiary(linked);
      setQueryParam("diary", null, true);
    }
  }, [linked]);
  const selected = useSyncExternalStore(subscribe, () => chosen);
  const diaries: HealthDiary[] = query.data ?? [];
  const own = diaries.find((diary) => diary.mine) ?? null;
  return { query, diaries, current: diaries.find((diary) => diary.owner_id === (linked ?? selected)) ?? own };
}
