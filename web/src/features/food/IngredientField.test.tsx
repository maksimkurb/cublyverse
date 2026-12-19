import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import {
  QtyChips,
  QtyStepperField,
  UnitField,
  qtyStep,
  quickSuggestionsFor,
  stepQtyValue,
} from "./IngredientField";

describe("QtyChips", () => {
  const suggestions = [
    { qty: 100, unit: "g" },
    { qty: 1, unit: "kg" },
  ];

  it("marks the chip matching the actual quantity and unit as pressed", () => {
    render(<QtyChips suggestions={suggestions} onPick={vi.fn()} qty="1" unit="kg" />);

    expect(screen.getByRole("button", { name: /100/ })).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("button", { name: /1 кг|1 kg/ })).toHaveAttribute("aria-pressed", "true");
  });

  it("marks nothing pressed when the amount matches no chip", () => {
    render(<QtyChips suggestions={suggestions} onPick={vi.fn()} qty="5" unit="g" />);

    for (const button of screen.getAllByRole("button")) {
      expect(button).toHaveAttribute("aria-pressed", "false");
    }
  });
});

describe("UnitField", () => {
  it("gives every instance a unique label id", () => {
    const { container } = render(
      <>
        <UnitField label="Единица" value="g" onChange={vi.fn()} />
        <UnitField label="Единица" value="g" onChange={vi.fn()} />
      </>,
    );

    const ids = Array.from(container.querySelectorAll("[id]")).map((node) => node.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("is a dropdown select, not a segmented group", () => {
    const onChange = vi.fn();
    render(<UnitField label="Единица" value="g" onChange={onChange} />);
    const select = screen.getByLabelText("Единица");
    expect(select.tagName).toBe("SELECT");
    expect(select).toHaveValue("g");
    expect(Array.from(select.querySelectorAll("option")).map((option) => option.textContent)).toEqual([
      "Без единицы",
      "г",
      "кг",
      "мл",
      "л",
      "шт",
    ]);
    fireEvent.change(select, { target: { value: "l" } });
    expect(onChange).toHaveBeenCalledWith("l");
  });
});

describe("quantity stepping", () => {
  it("scales mass and volume steps with the current value and keeps counts at one", () => {
    expect(qtyStep("g", 0)).toBe(1);
    expect(qtyStep("г", 9)).toBe(1);
    expect(qtyStep("g", 10)).toBe(10);
    expect(qtyStep("ml", 50)).toBe(10);
    expect(qtyStep("g", 100)).toBe(50);
    expect(qtyStep("ml", 450)).toBe(50);
    expect(qtyStep("ml", 500)).toBe(100);
    expect(qtyStep("kg", 2)).toBe(1);
    expect(qtyStep("l", 1.5)).toBe(1);
    expect(qtyStep("pcs", 50)).toBe(1);
    expect(qtyStep("", 50)).toBe(1);
  });

  it("steps input strings, never going below zero", () => {
    expect(stepQtyValue("", "g", 1)).toBe("1");
    expect(stepQtyValue("200", "g", -1)).toBe("150");
    expect(stepQtyValue("0", "g", -1)).toBe("0");
    expect(stepQtyValue("500", "ml", 1)).toBe("600");
    expect(stepQtyValue("1", "l", 1)).toBe("2");
    expect(stepQtyValue("1,5", "kg", 1)).toBe("2,5");
    expect(stepQtyValue("abc", "pcs", 1)).toBe("1");
  });

  it("renders − and + buttons on the sides of the quantity field", () => {
    const onChange = vi.fn();
    const { rerender } = render(<QtyStepperField label="Количество" value="0" unit="g" onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Больше: Количество" }));
    expect(onChange).toHaveBeenCalledWith("1");
    rerender(<QtyStepperField label="Количество" value="300" unit="g" onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Меньше: Количество" }));
    expect(onChange).toHaveBeenCalledWith("250");
    expect(screen.getByLabelText("Количество")).toHaveValue("300");
  });

  it("keeps dictionary quick chips and derives fallback ones", () => {
    expect(
      quickSuggestionsFor({
        id: "milk",
        name: "Молоко",
        aisle: "dairy",
        default_qty: 1,
        default_unit: "l",
        suggestions: [
          { qty: 1, unit: "l" },
          { qty: 2, unit: "l" },
        ],
      }),
    ).toEqual([
      { qty: 1, unit: "l" },
      { qty: 2, unit: "l" },
    ]);
    expect(quickSuggestionsFor(null).map((chip) => `${chip.qty} ${chip.unit}`)).toEqual(["1 pcs", "500 g", "1 kg", "1 l"]);
  });
});
