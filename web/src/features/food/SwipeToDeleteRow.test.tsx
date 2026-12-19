import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { SWIPE_DELETE_THRESHOLD_PX, SwipeToDeleteRow } from "./SwipeToDeleteRow";

function pointer(type: "down" | "move" | "up", el: Element, clientX: number, clientY = 10) {
  const event = new MouseEvent(`pointer${type}`, {
    bubbles: true,
    cancelable: true,
    clientX,
    clientY,
    button: 0,
  });
  Object.defineProperty(event, "pointerId", { value: 1 });
  Object.defineProperty(event, "pointerType", { value: "touch" });
  Object.defineProperty(event, "isPrimary", { value: true });
  fireEvent(el, event);
}

function renderRow(onDelete = vi.fn()) {
  render(
    <ul>
      <SwipeToDeleteRow deleteLabel="Убрать Молоко" onDelete={onDelete}>
        <div>Молоко</div>
      </SwipeToDeleteRow>
    </ul>,
  );
  const row = screen.getByText("Молоко").closest("li") as HTMLElement;
  return { onDelete, row };
}

describe("SwipeToDeleteRow", () => {
  it("deletes after a strong swipe to the left", () => {
    const { onDelete, row } = renderRow();

    pointer("down", row, 260);
    pointer("move", row, 260 - SWIPE_DELETE_THRESHOLD_PX - 12);
    pointer("up", row, 260 - SWIPE_DELETE_THRESHOLD_PX - 12);

    expect(onDelete).toHaveBeenCalledTimes(1);
    expect(row).toHaveClass("cv-swipe-row");
  });

  it("snaps back after a short swipe and ignores vertical scrolling", () => {
    const { onDelete, row } = renderRow();

    pointer("down", row, 260);
    pointer("move", row, 260 - 40, 10);
    expect(row.className).toContain("is-dragging");
    pointer("up", row, 260 - 40, 10);
    expect(onDelete).not.toHaveBeenCalled();
    expect(row.className).not.toContain("is-dragging");

    // Mostly vertical movement is scrolling, not swiping.
    pointer("down", row, 260, 10);
    pointer("move", row, 220, 120);
    pointer("up", row, 220, 120);
    expect(onDelete).not.toHaveBeenCalled();
  });

  it("does nothing when disabled", () => {
    const onDelete = vi.fn();
    render(
      <ul>
        <SwipeToDeleteRow deleteLabel="Убрать" onDelete={onDelete} disabled>
          <div>Хлеб</div>
        </SwipeToDeleteRow>
      </ul>,
    );
    const row = screen.getByText("Хлеб").closest("li") as HTMLElement;
    pointer("down", row, 260);
    pointer("move", row, 100);
    pointer("up", row, 100);
    expect(onDelete).not.toHaveBeenCalled();
  });
});
