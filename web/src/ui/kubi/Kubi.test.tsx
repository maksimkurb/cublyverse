import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { FillPips, FillRing, Kubi } from "./Kubi";
import { DishArt, dishKindOf } from "./Dish";

describe("Kubi", () => {
  it("renders every mood with its accessible label", () => {
    for (const mood of ["wait", "glad", "worry", "cook", "almost", "talk", "listen", "wink", "calm"] as const) {
      const { unmount } = render(<Kubi mood={mood} fill={0.5} app="food" label={`Настроение ${mood}`} />);
      expect(screen.getByRole("img", { name: `Настроение ${mood}` })).toBeInTheDocument();
      unmount();
    }
  });

  it("is decorative without a label", () => {
    const { container } = render(<Kubi mood="glad" fill={1} />);
    expect(container.querySelector(".kb-kubi")?.getAttribute("aria-hidden")).toBe("true");
  });
});

describe("FillRing", () => {
  const arc = (container: HTMLElement) => container.querySelector(".kb-ring__fill")?.getAttribute("stroke-dasharray");

  it("carries the none/low/have label, the share and the material colour", () => {
    const { container } = render(<FillRing fill={0.32} color="#8b919e" label="мало" dot />);
    expect(screen.getByRole("img", { name: "мало" })).toHaveStyle({ "--kb-ring-c": "#8b919e" });
    expect(arc(container)).toBe("32 100");
    expect(container.querySelector(".kb-ring__dot")).not.toBeNull();
  });

  it("clamps out-of-range fills, draws no arc for nothing and is decorative without a label", () => {
    const full = render(<FillRing fill={2} />);
    expect(arc(full.container)).toBe("100 100");
    expect(full.container.querySelector(".kb-ring")).toHaveAttribute("aria-hidden", "true");
    expect(full.container.querySelector(".kb-ring__dot")).toBeNull();
    const none = render(<FillRing fill={-1} />);
    expect(none.container.querySelector(".kb-ring__fill")).toBeNull();
  });
});

describe("FillPips", () => {
  it("announces N из M and draws that many filled pips", () => {
    const { container } = render(<FillPips have={12} total={19} label="Клетчатка" />);
    expect(screen.getByRole("img", { name: "Клетчатка: 12 из 19" })).toBeInTheDocument();
    expect(container.querySelectorAll(".kb-pips__pip--on")).toHaveLength(12);
    expect(container.querySelectorAll(".kb-pips__pip")).toHaveLength(19);
  });

  it("clamps have to total", () => {
    render(<FillPips have={9} total={5} label="Продукты" />);
    expect(screen.getByRole("img", { name: "Продукты: 5 из 5" })).toBeInTheDocument();
  });
});

describe("DishArt", () => {
  it("renders a decorative plate for each kind", () => {
    for (const kind of ["soup", "porridge", "main", "buckwheat", "lentil", "syrniki", "salad", "generic"] as const) {
      const { container, unmount } = render(<DishArt kind={kind} size={52} />);
      expect(container.querySelector("svg")).not.toBeNull();
      unmount();
    }
  });

  it("maps API dish types to plate kinds", () => {
    expect(dishKindOf("soup")).toBe("soup");
    expect(dishKindOf("porridge")).toBe("porridge");
    expect(dishKindOf("salad")).toBe("salad");
    expect(dishKindOf("unknown")).toBe("generic");
    expect(dishKindOf(null)).toBe("generic");
  });
});
