import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { leaveLoginPages, rememberLoginEntry } from "./loginHistory";

beforeEach(() => {
  window.sessionStorage.clear();
  window.history.replaceState(null, "");
});
afterEach(() => vi.restoreAllMocks());

describe("history of the sign-in", () => {
  it("goes back past the provider's pages to the login screen", () => {
    const go = vi.spyOn(window.history, "go").mockImplementation(() => {});
    const before = window.history.length;
    rememberLoginEntry();
    expect(window.history.length).toBe(before + 1);
    // Two pages of the provider and the app itself.
    for (const page of ["1", "2", "app"]) {
      window.history.pushState(null, "", `?${page}`);
    }
    expect(leaveLoginPages()).toBe(true);
    expect(go).toHaveBeenCalledWith(-4);
    // Only once.
    expect(leaveLoginPages()).toBe(false);
  });

  it("stays when the person came back without signing in", () => {
    const go = vi.spyOn(window.history, "go").mockImplementation(() => {});
    rememberLoginEntry();
    expect(leaveLoginPages()).toBe(false);
    expect(go).not.toHaveBeenCalled();
  });

  it("does nothing on an ordinary start", () => {
    expect(leaveLoginPages()).toBe(false);
  });
});
