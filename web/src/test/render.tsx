import { render, type RenderResult } from "@testing-library/react";
import type { ReactElement } from "react";

import { HostContext } from "../host/HostContext";
import type { HostBridge } from "../host/types";
import { FabProvider } from "../ui/fabs";
import { makeFakeHost } from "./fakeHost";

/**
 * Renders a component with a fake host and the shell FAB provider, so a screen
 * that registers its primary action exposes the same floating button as in the
 * app.
 */
export function renderWithHost(ui: ReactElement, host: HostBridge = makeFakeHost()): RenderResult {
  return render(
    <HostContext.Provider value={host}>
      <FabProvider>{ui}</FabProvider>
    </HostContext.Provider>,
  );
}
