import { render, screen } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";

import { AssistantChat } from "./AssistantChat";

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

describe("AssistantChat", () => {
  beforeAll(() => {
    vi.stubGlobal("ResizeObserver", ResizeObserverStub);
  });

  it("renders the thread with its composer", async () => {
    render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
    expect(await screen.findByPlaceholderText("Напишите Куби…")).toBeTruthy();
  });
});
