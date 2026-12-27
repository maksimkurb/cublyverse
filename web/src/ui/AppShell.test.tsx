import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { AppShell } from "./AppShell";

afterEach(() => window.history.replaceState(null, "", "/"));

describe("AppShell", () => {
  it("nests the tabs of the open section in the menu and marks the open one", () => {
    window.history.replaceState(null, "", "/app/food?tab=shopping");
    render(<AppShell route="/food">экран</AppShell>);
    const tabs = screen.getByRole("group", { name: "Покушать: вкладки" });
    expect(within(tabs).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([
      "/app/food",
      "/app/food?tab=recipes",
      "/app/food?tab=shopping",
      "/app/food?tab=pantry",
    ]);
    expect(within(tabs).getByRole("link", { current: "page" })).toHaveTextContent("Купить");
    expect(screen.queryByRole("group", { name: "Склад: вкладки" })).not.toBeInTheDocument();
  });

  it("marks no tab on a screen nested in the section", () => {
    window.history.replaceState(null, "", "/app/food/recipe/1");
    render(<AppShell route="/food/recipe/1">экран</AppShell>);
    expect(within(screen.getByRole("group", { name: "Покушать: вкладки" })).queryByRole("link", { current: "page" })).toBeNull();
    expect(screen.getByRole("link", { name: "Покушать" })).toHaveAttribute("aria-current", "page");
  });
});
