import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { FillCube, FillPips, Kubi } from "./Kubi";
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
    expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  });

  it("gives every instance unique clip ids", () => {
    const { container } = render(
      <>
        <Kubi mood="wait" fill={0} />
        <Kubi mood="glad" fill={1} />
      </>,
    );
    const ids = [...container.querySelectorAll("clipPath")].map((node) => node.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids.length).toBeGreaterThan(0);
  });

  it("uses the app palette and steam when asked", () => {
    const { container } = render(<Kubi mood="cook" fill={0.75} app="food" steam label="Куби готовит" />);
    const svg = container.querySelector("svg");
    expect(svg?.getAttribute("viewBox")).toBe("0 -10 120 134");
    expect(svg?.querySelectorAll("path").length).toBeGreaterThan(0);
  });
});

describe("FillCube", () => {
  it("carries the none/low/have label and fill level", () => {
    render(<FillCube fill={0.32} color="#8b919e" size={28} label="мало" />);
    const cube = screen.getByRole("img", { name: "мало" });
    expect(cube).toBeInTheDocument();
    expect(cube).toHaveStyle({ "--kb-cube-f": "32%" });
  });

  it("clamps out-of-range fills", () => {
    render(<FillCube fill={2} label="есть" />);
    expect(screen.getByRole("img", { name: "есть" })).toHaveStyle({ "--kb-cube-f": "100%" });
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
