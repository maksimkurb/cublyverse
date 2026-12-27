import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { AskField, FabProvider, useRegisterVoiceFab } from "./fabs";

function Voice() {
  useRegisterVoiceFab({ workspaceId: "space-1", screen: "craft", week: "", available: false });
  return null;
}

describe("FabProvider", () => {
  it("shows no bar on a screen with neither voice nor a field", () => {
    const { container } = render(
      <FabProvider>
        <p>screen</p>
      </FabProvider>,
    );
    expect(container.querySelector(".kb-askbar")).toBeNull();
  });

  it("holds only the text line and the microphone, no action of the screen", () => {
    const { container } = render(
      <FabProvider>
        <Voice />
      </FabProvider>,
    );
    const bar = within(container.querySelector<HTMLElement>(".kb-askbar")!);
    expect(bar.getAllByRole("button").map((button) => button.getAttribute("aria-label"))).toEqual([
      "Спросить Куби",
      "Голосовой ассистент Куби",
    ]);
  });

  it("lets a screen type into the bar", () => {
    render(
      <FabProvider>
        <AskField label="Новое дело" placeholder="Добавить дело…" submitLabel="Добавить" value="" maxLength={10} onChange={vi.fn()} onSubmit={vi.fn()} />
      </FabProvider>,
    );
    expect(screen.getByRole("textbox", { name: "Новое дело" })).toBeInTheDocument();
  });
});
