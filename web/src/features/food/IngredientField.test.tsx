import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { QtyChips, UnitField } from "./IngredientField";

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
});
