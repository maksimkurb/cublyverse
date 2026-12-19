import { afterEach, describe, expect, it, vi } from "vitest";

import { navigate } from "./router";

describe("navigate", () => {
  afterEach(() => {
    window.history.replaceState(null, "", "/");
    vi.restoreAllMocks();
  });

  it("pushes the route under the app base and scrolls to the top", () => {
    const scroll = vi.spyOn(window, "scrollTo").mockImplementation(() => undefined);

    navigate("/food");

    expect(window.location.pathname).toBe("/app/food");
    expect(scroll).toHaveBeenCalledWith(0, 0);
  });

  it("does nothing when already on the route", () => {
    const scroll = vi.spyOn(window, "scrollTo").mockImplementation(() => undefined);
    navigate("/food");
    scroll.mockClear();

    navigate("/food");

    expect(scroll).not.toHaveBeenCalled();
  });
});

describe("setQueryParam", () => {
  it("sets and removes one parameter and keeps the others", async () => {
    const { setQueryParam } = await import("./router");
    window.history.replaceState(null, "", "/app/craft?tab=projects");
    setQueryParam("assistant", "voice");
    expect(window.location.search).toBe("?tab=projects&assistant=voice");
    setQueryParam("assistant", null, true);
    expect(window.location.search).toBe("?tab=projects");
  });
});
