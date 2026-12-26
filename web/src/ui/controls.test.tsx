import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { Button, Menu, computeMenuPlacement, Sheet } from "./controls";

describe("Button loading", () => {
  it("shows a decorative spinner and keeps the label while busy", () => {
    const { container } = render(<Button loading>Сохранить</Button>);
    const button = screen.getByRole("button", { name: "Сохранить" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(container.querySelector(".cv-btn__spinner")).not.toBeNull();
  });

  it("renders no spinner when not loading", () => {
    const { container } = render(<Button>Сохранить</Button>);
    expect(container.querySelector(".cv-btn__spinner")).toBeNull();
  });
});

describe("computeMenuPlacement", () => {
  it("keeps the default below-anchor placement with room to spare", () => {
    const placement = computeMenuPlacement(
      { top: 100, bottom: 136, left: 200, right: 236 },
      { width: 390, height: 844 },
      { width: 180, height: 96 },
    );
    expect(placement).toEqual({ flipUp: false, left: 56, width: 180, maxWidth: 180 });
  });

  it("flips up when the space below cannot fit the list", () => {
    const placement = computeMenuPlacement(
      { top: 700, bottom: 736, left: 200, right: 236 },
      { width: 390, height: 844 },
      { width: 180, height: 200 },
    );
    expect(placement.flipUp).toBe(true);
    expect(placement.left).toBe(56);
  });

  it("does not flip when there is even less room above", () => {
    const placement = computeMenuPlacement(
      { top: 10, bottom: 46, left: 200, right: 236 },
      { width: 390, height: 200 },
      { width: 180, height: 300 },
    );
    expect(placement.flipUp).toBe(false);
  });

  it("clamps to 12px from the left edge", () => {
    const placement = computeMenuPlacement(
      { top: 100, bottom: 136, left: 0, right: 36 },
      { width: 390, height: 844 },
      { width: 180, height: 96 },
    );
    expect(placement.left).toBe(12);
  });

  it("clamps to 12px from the right edge", () => {
    const placement = computeMenuPlacement(
      { top: 100, bottom: 136, left: 354, right: 390 },
      { width: 390, height: 844 },
      { width: 180, height: 96 },
    );
    expect(placement.left).toBe(198);
  });

  it("shrinks the max width when the menu is wider than the viewport margins", () => {
    const placement = computeMenuPlacement(
      { top: 100, bottom: 136, left: 10, right: 46 },
      { width: 200, height: 844 },
      { width: 300, height: 96 },
    );
    expect(placement).toEqual({ flipUp: false, left: 12, width: 176, maxWidth: 176 });
  });
});

describe("Menu", () => {
  it("opens with an inline viewport-safe placement and runs the item", () => {
    const onSelect = vi.fn();
    render(<Menu label="Действия недели" items={[{ label: "Собрать неделю", onSelect }]} />);

    fireEvent.click(screen.getByRole("button", { name: "Действия недели" }));
    const list = screen.getByRole("menu");
    // jsdom measures a zero rect, so the clamp pins the list 12px from the
    // left edge; the max-width is always set inline.
    expect(list.style.left).toBe("12px");
    expect(list.style.maxWidth).not.toBe("");
    expect(list.style.width).toBe(list.style.maxWidth);
    // Next to the app, so no bar or scroll container of the screen covers it.
    expect(list.parentElement).toBe(document.body);
    expect(list.style.position).toBe("fixed");
    expect(list.style.top).toBe("4px");

    fireEvent.click(screen.getByRole("menuitem", { name: "Собрать неделю" }));
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("flips up with top reset to auto when the anchor hugs the bottom", () => {
    const rect = { x: 300, y: 700, width: 40, height: 40, top: 700, bottom: 740, left: 300, right: 340, toJSON: () => undefined };
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(rect as DOMRect);
    try {
      render(
        <Menu
          label="Действия недели"
          items={[
            { label: "Собрать заново", onSelect: () => undefined },
            { label: "С клетчаткой", onSelect: () => undefined },
            { label: "С белком", onSelect: () => undefined },
            { label: "Лёгкая", onSelect: () => undefined },
          ]}
        />,
      );
      fireEvent.click(screen.getByRole("button", { name: "Действия недели" }));
      const list = screen.getByRole("menu");
      expect(list.dataset.flip).toBe("up");
      expect(list.style.bottom).toBe(`${window.innerHeight - 700 + 4}px`);
      expect(list.style.top).toBe("auto");
    } finally {
      spy.mockRestore();
    }
  });

  it("draws the red dot on the trigger only while active", () => {
    const items = [{ label: "В магазине", checked: false, onSelect: () => undefined }];
    const { rerender } = render(<Menu label="Действия списка" items={items} />);
    const trigger = screen.getByRole("button", { name: "Действия списка" });
    expect(screen.queryByTestId("menu-active-dot")).not.toBeInTheDocument();
    expect(trigger).not.toHaveAttribute("data-active");

    rerender(<Menu label="Действия списка" items={items} active />);
    expect(screen.getByTestId("menu-active-dot")).toBeInTheDocument();
    expect(trigger).toHaveAttribute("data-active", "true");

    rerender(<Menu label="Действия списка" items={items} active={false} />);
    expect(screen.queryByTestId("menu-active-dot")).not.toBeInTheDocument();
  });

  it("renders a backdrop above the page while open and closes on it", () => {
    render(<Menu label="Действия" items={[{ label: "Пункт", onSelect: () => undefined }]} />);
    fireEvent.click(screen.getByRole("button", { name: "Действия" }));
    const backdrop = document.querySelector(".cv-menu__backdrop");
    expect(backdrop).not.toBeNull();
    fireEvent.pointerDown(backdrop as Element);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("draws the check only on a ticked item", () => {
    render(
      <Menu
        label="Действия списка"
        items={[
          { label: "В магазине", checked: true, onSelect: () => undefined },
          { label: "Показать скрытые", checked: false, onSelect: () => undefined },
        ]}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    const ticked = screen.getByRole("menuitemcheckbox", { name: "В магазине" });
    expect(ticked.querySelector(".cv-menu__label")).not.toBeNull();
    expect(ticked.querySelector(".cv-menu__check")).toHaveTextContent("✓");
    const unticked = screen.getByRole("menuitemcheckbox", { name: "Показать скрытые" });
    expect(unticked.querySelector(".cv-menu__check")).toBeNull();
    expect(document.querySelectorAll(".cv-menu__label")).toHaveLength(2);
  });

  it("moves focus with arrows/Home/End and returns it to the trigger on Escape", () => {
    const noop = () => undefined;
    render(
      <Menu
        label="Действия"
        items={[
          { label: "Первый", onSelect: noop },
          { label: "Второй", onSelect: noop },
          { label: "Третий", onSelect: noop },
        ]}
      />,
    );
    const trigger = screen.getByRole("button", { name: "Действия" });
    fireEvent.click(trigger);

    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Первый" }));
    fireEvent.keyDown(window, { key: "ArrowDown" });
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Второй" }));
    fireEvent.keyDown(window, { key: "ArrowDown" });
    fireEvent.keyDown(window, { key: "ArrowDown" });
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Первый" }));
    fireEvent.keyDown(window, { key: "End" });
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Третий" }));
    fireEvent.keyDown(window, { key: "Home" });
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Первый" }));
    fireEvent.keyDown(window, { key: "ArrowUp" });
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "Третий" }));

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(document.activeElement).toBe(trigger);
  });

  it("renders icons on items and gives the list an explicit full width", () => {
    render(
      <Menu
        label="Действия"
        items={[
          { label: "Пункт", icon: <span data-testid="item-icon">★</span>, onSelect: () => undefined },
        ]}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Действия" }));
    const item = screen.getByRole("menuitem", { name: "Пункт" });
    expect(item.querySelector(".cv-menu__icon")).not.toBeNull();
    expect(screen.getByTestId("item-icon")).toBeInTheDocument();
    const list = screen.getByRole("menu");
    expect(list.style.width).not.toBe("");
    expect(list.style.width).toBe(list.style.maxWidth);
  });

  it("stays inside a dialog, which makes everything outside it inert", () => {
    render(
      <Sheet title="Лист" onClose={() => undefined}>
        <Menu label="Действия" items={[{ label: "Пункт", onSelect: () => undefined }]} />
      </Sheet>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Действия" }));
    expect(screen.getByRole("dialog")).toContainElement(screen.getByRole("menu"));
  });

  it("closes when the page scrolls", () => {
    render(<Menu label="Действия" items={[{ label: "Пункт", onSelect: () => undefined }]} />);
    fireEvent.click(screen.getByRole("button", { name: "Действия" }));
    fireEvent.scroll(window);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("closes on Escape", () => {
    render(<Menu label="Действия" items={[{ label: "Пункт", onSelect: () => undefined }]} />);
    fireEvent.click(screen.getByRole("button", { name: "Действия" }));
    expect(screen.getByRole("menu")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });
});
