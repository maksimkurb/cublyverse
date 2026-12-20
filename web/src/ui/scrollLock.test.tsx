import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { useScrollLock } from "./scrollLock";

describe("useScrollLock", () => {
  it("freezes the page while mounted and frees it after the last lock", () => {
    const first = renderHook(() => useScrollLock());
    expect(document.documentElement.style.overflow).toBe("hidden");
    const second = renderHook(() => useScrollLock());
    first.unmount();
    expect(document.documentElement.style.overflow).toBe("hidden");
    second.unmount();
    expect(document.documentElement.style.overflow).toBe("");
    expect(document.body.style.overflow).toBe("");
  });
});
