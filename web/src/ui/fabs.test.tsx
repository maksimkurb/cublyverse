import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { FabProvider, useFabAction } from "./fabs";

function Screen({ label, onSelect }: { label: string | null; onSelect: () => void }) {
  useFabAction(label, onSelect);
  return <p>screen</p>;
}

describe("FabProvider", () => {
  it("renders the registered primary action and runs it", () => {
    const onSelect = vi.fn();
    render(
      <FabProvider>
        <Screen label="Новое напоминание" onSelect={onSelect} />
      </FabProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Новое напоминание" }));

    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it("clears the action when the screen unmounts", () => {
    const { rerender } = render(
      <FabProvider>
        <Screen label="Новое" onSelect={() => {}} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Новое" })).toBeInTheDocument();

    rerender(
      <FabProvider>
        <p>другой экран</p>
      </FabProvider>,
    );
    expect(screen.queryByRole("button", { name: "Новое" })).not.toBeInTheDocument();
  });

  it("returns to the previous screen action when a nested one closes", () => {
    function Nested({ open }: { open: boolean }) {
      useFabAction(open ? "Внутри" : null, () => {});
      return null;
    }
    const { rerender } = render(
      <FabProvider>
        <Screen label="Снаружи" onSelect={() => {}} />
        <Nested open={false} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Снаружи" })).toBeInTheDocument();

    rerender(
      <FabProvider>
        <Screen label="Снаружи" onSelect={() => {}} />
        <Nested open />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Внутри" })).toBeInTheDocument();

    rerender(
      <FabProvider>
        <Screen label="Снаружи" onSelect={() => {}} />
        <Nested open={false} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Снаружи" })).toBeInTheDocument();
  });

  it("hides the feature FAB together with the voice and receipt buttons on scroll down", () => {
    let scrollY = 0;
    Object.defineProperty(window, "scrollY", { configurable: true, get: () => scrollY });
    render(
      <FabProvider>
        <Screen label="Новое напоминание" onSelect={() => {}} />
      </FabProvider>,
    );
    const fab = screen.getByRole("button", { name: "Новое напоминание" });
    expect(fab).not.toHaveClass("cv-fab--hidden");

    scrollY = 200;
    fireEvent.scroll(window);
    expect(fab).toHaveClass("cv-fab--hidden");

    scrollY = 0;
    fireEvent.scroll(window);
    expect(fab).not.toHaveClass("cv-fab--hidden");
  });
});
