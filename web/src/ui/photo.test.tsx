import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { Lightbox } from "./photo";
import { HostContext } from "../host/HostContext";
import { makeFakeHost } from "../test/fakeHost";

describe("Lightbox", () => {
  it("focuses the visible close button on open and closes from it", () => {
    const onClose = vi.fn();
    render(
      <HostContext.Provider value={makeFakeHost()}>
        <Lightbox url="https://example.ru/photo.jpg" alt="Борщ" onClose={onClose} />
      </HostContext.Provider>,
    );

    const close = screen.getByRole("button", { name: "Закрыть фото" });
    expect(document.activeElement).toBe(close);

    fireEvent.click(close);
    expect(onClose).toHaveBeenCalled();
  });
});
