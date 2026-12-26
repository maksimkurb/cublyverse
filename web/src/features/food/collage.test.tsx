import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { FoodPlanEntry } from "../../api/client";
import { collagePieces, dayDishes } from "./collage";
import { DayCollage } from "./DayCollage";

const entry = (overrides: Partial<FoodPlanEntry>) =>
  ({ day: "2026-12-26", slot: "dinner", title: "Борщ", photo: "/a.jpg", recipe_id: "r", ...overrides }) as FoodPlanEntry;

describe("collagePieces", () => {
  it("gives one dish the whole frame", () => {
    expect(collagePieces(1, 0.6)).toEqual([{ left: "0%", width: "100%", clipPath: "polygon(0% 0, 100% 0, 100% 100%, 0% 100%)" }]);
  });

  it.each([2, 3, 4])("covers the frame with %i overlapping boxes", (count) => {
    const pieces = collagePieces(count, 0.62).map((piece) => ({ left: parseFloat(piece.left), width: parseFloat(piece.width) }));
    expect(pieces).toHaveLength(count);
    expect(pieces[0]!.left).toBe(0);
    expect(pieces[count - 1]!.left + pieces[count - 1]!.width).toBeCloseTo(100, 1);
    for (let i = 1; i < count; i++) {
      // The boxes overlap by the lean of the cut: tan 15° of the height.
      expect(pieces[i - 1]!.left + pieces[i - 1]!.width - pieces[i]!.left).toBeCloseTo(16.6, 1);
    }
  });
});

describe("DayCollage", () => {
  it("shows the dishes of the day by meal and opens the tapped one", () => {
    const dishes = dayDishes([entry({}), entry({ slot: "breakfast", title: "Каша" }), entry({ day: "2026-12-27", title: "Плов" })], "2026-12-26");
    const onOpen = vi.fn();
    render(<DayCollage entries={dishes} ratio={0.62} onOpen={onOpen} />);
    expect(screen.getAllByRole("button").map((button) => button.getAttribute("aria-label"))).toEqual([
      "Завтрак на фото: Каша",
      "Ужин на фото: Борщ",
    ]);
    fireEvent.click(screen.getByRole("button", { name: "Ужин на фото: Борщ" }));
    expect(onOpen).toHaveBeenCalledWith(dishes[1]);
  });

  it("draws a plate for a dish without a photo or with a broken one", () => {
    const { container } = render(<DayCollage entries={[entry({ photo: null }), entry({ slot: "lunch" })]} ratio={0.62} onOpen={() => {}} />);
    expect(container.querySelectorAll("svg")).toHaveLength(1);
    fireEvent.error(container.querySelector("img")!);
    expect(container.querySelectorAll("svg")).toHaveLength(2);
  });
});
