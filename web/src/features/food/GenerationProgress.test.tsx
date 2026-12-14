import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithHost } from "../../test/render";
import { GenerationProgress } from "./GenerationProgress";

describe("GenerationProgress", () => {
  it("is indeterminate without a progress value", () => {
    renderWithHost(<GenerationProgress label="Собираем неделю…" />);

    const bar = screen.getByRole("progressbar", { name: "Собираем неделю…" });
    expect(bar).not.toHaveAttribute("aria-valuenow");
    expect(bar.querySelector(".food-genprogress__fill--indeterminate")).not.toBeNull();
  });

  it("is determinate when a progress value is given", () => {
    renderWithHost(<GenerationProgress label="Подбираем блюда…" progress={0.4} />);

    const bar = screen.getByRole("progressbar", { name: "Подбираем блюда…" });
    expect(bar).toHaveAttribute("aria-valuemin", "0");
    expect(bar).toHaveAttribute("aria-valuemax", "100");
    expect(bar).toHaveAttribute("aria-valuenow", "40");
    expect(bar.querySelector(".food-genprogress__fill")).toHaveStyle({ width: "40%" });
  });
});
