import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { namedComponents } from "./named";

function draw(name: "InfoCard" | "Checklist", props: Record<string, unknown>, dispatch = vi.fn()) {
  const component = namedComponents[name];
  const parsed = component.properties.parse(props);
  const node = (component.render as (p: Record<string, unknown>) => React.ReactNode)({ ...parsed, $status: "done", $dispatch: dispatch });
  return { dispatch, ...render(<>{node}</>) };
}

describe("named present components", () => {
  it("InfoCard draws the shared card and fires its action", () => {
    const { dispatch, container } = draw("InfoCard", {
      title: "Итоги",
      subtitle: "3 пункта",
      rows: [{ title: "Нитки", subtitle: "белые", value: "2 шт", status: "мало" }],
      actions: [
        { label: "Открыть", action: "open_stock" },
        { label: "Позже", action: "later" },
      ],
    });
    expect(container.querySelector(".cv-card__head")).not.toBeNull();
    expect(screen.getByText("Итоги")).toBeTruthy();
    expect(screen.getByText("мало")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Открыть" }));
    expect(dispatch).toHaveBeenCalledWith({ type: "open_stock" });
    expect(container.querySelectorAll(".cv-card__foot button")).toHaveLength(2);
  });

  it("InfoCard rejects more than two actions", () => {
    const parsed = namedComponents.InfoCard.properties.safeParse({
      title: "x",
      rows: [],
      actions: [1, 2, 3].map((n) => ({ label: `a${n}`, action: `t${n}` })),
    });
    expect(parsed.success).toBe(false);
  });

  it("Checklist ticks and dispatches the action with the row", () => {
    const { dispatch } = draw("Checklist", {
      title: "Взять с собой",
      items: [{ title: "Паспорт" }, { title: "Билеты", checked: true }],
      action: "tick",
    });
    const boxes = screen.getAllByRole("checkbox");
    expect(boxes[1].getAttribute("aria-checked")).toBe("true");
    fireEvent.click(boxes[0]);
    expect(boxes[0].getAttribute("aria-checked")).toBe("true");
    expect(dispatch).toHaveBeenCalledWith({ type: "tick", index: 0, checked: true, title: "Паспорт" });
  });
});
