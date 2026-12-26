import { useEffect, useRef } from "react";

import { useQueryParam } from "../../router/router";

/** Runs `refresh` when the assistant closes: it may have changed the data. */
export function useAfterAssistant(refresh: () => void): void {
  const open = useQueryParam("assistant") !== null;
  const wasOpen = useRef(open);
  const latest = useRef(refresh);
  latest.current = refresh;
  useEffect(() => {
    if (wasOpen.current && !open) {
      latest.current();
    }
    wasOpen.current = open;
  }, [open]);
}
