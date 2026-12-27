import { describe, expect, it, vi } from "vitest";

import { createBrowserBridge, type HostWindow } from "./bridges";

function phone(coarse = true) {
  const watchers: FakeWatcher[] = [];
  class FakeWatcher {
    onclose: (() => void) | null = null;
    alive = true;
    constructor() {
      watchers.push(this);
    }
    destroy() {
      this.alive = false;
    }
    /** The system «back». */
    back() {
      this.alive = false;
      this.onclose?.();
    }
  }
  const win = { CloseWatcher: FakeWatcher, matchMedia: (query: string) => ({ matches: coarse && query.includes("coarse") }) } as unknown as HostWindow;
  return { bridge: createBrowserBridge(win), watchers, alive: () => watchers.filter((item) => item.alive) };
}

describe("the system back of a phone", () => {
  it("reaches the open dialog, one press at a time", () => {
    const { bridge, alive } = phone();
    const back = vi.fn();
    bridge.backButton.onClick(back);
    expect(alive()).toHaveLength(0);
    bridge.backButton.show();
    bridge.backButton.show();
    expect(alive()).toHaveLength(1);
    alive()[0].back();
    expect(back).toHaveBeenCalledTimes(1);
    // Another dialog may still be open below.
    alive()[0].back();
    expect(back).toHaveBeenCalledTimes(2);
  });

  it("leaves back to the browser when nothing is open", () => {
    const { bridge, alive } = phone();
    bridge.backButton.show();
    bridge.backButton.hide();
    expect(alive()).toHaveLength(0);
  });

  it("is off on a computer", () => {
    const { bridge, watchers } = phone(false);
    bridge.backButton.show();
    expect(watchers).toHaveLength(0);
  });
});
