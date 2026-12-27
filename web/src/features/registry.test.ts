import { describe, expect, it } from "vitest";

import type { Me } from "../api/client";
import { homeRouteFor, visibleFeatures } from "./registry";

const user = (disabled: Me["disabled_modules"]) => ({ disabled_modules: disabled }) as Me;

describe("sections of the menu", () => {
  it("leaves out what the user has hidden", () => {
    expect(visibleFeatures(user(["craft", "food"])).map((feature) => feature.id)).toEqual(["reminders", "health"]);
  });

  it("starts with the first visible section, or the profile", () => {
    expect(homeRouteFor(user(["reminders"]))).toBe("/craft");
    expect(homeRouteFor(user(["reminders", "craft", "food", "health"]))).toBe("/profile");
  });
});
