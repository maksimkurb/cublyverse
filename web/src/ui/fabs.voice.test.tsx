import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { FabProvider, useRegisterVoiceFab } from "./fabs";

vi.mock("../features/food/VoiceSheet", () => ({
  VoiceMic: ({ screen, workspaceId }: { screen: string; workspaceId: string }) => (
    <button type="button" aria-label="Реальный голос">
      {screen}:{workspaceId}
    </button>
  ),
}));

type VoiceContext = Parameters<typeof useRegisterVoiceFab>[0];

function Screen({ voice }: { voice: VoiceContext }) {
  useRegisterVoiceFab(voice);
  return <p>screen</p>;
}

describe("VoiceAssistantFab", () => {
  it("renders the real assistant in every registered module", async () => {
    const { rerender } = render(
      <FabProvider>
        <Screen voice={{ workspaceId: "rem-1", screen: "reminders", week: "", available: true }} />
      </FabProvider>,
    );
    expect(await screen.findByRole("button", { name: "Реальный голос" })).toHaveTextContent("reminders:rem-1");

    rerender(
      <FabProvider>
        <Screen voice={{ workspaceId: "craft-1", screen: "craft", week: "", available: true }} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Реальный голос" })).toHaveTextContent("craft:craft-1");

    rerender(
      <FabProvider>
        <Screen voice={{ workspaceId: "", screen: "profile", week: "", available: true }} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Реальный голос" })).toHaveTextContent("profile:");
  });

  it("renders no microphone at all without a registered context (settings)", () => {
    render(
      <FabProvider>
        <Screen voice={null} />
      </FabProvider>,
    );
    expect(screen.queryByRole("button", { name: /Голосовой|Реальный голос/ })).not.toBeInTheDocument();
  });

  it("keeps an honest unavailable sheet when voice is not configured", () => {
    render(
      <FabProvider>
        <Screen voice={{ workspaceId: "rem-1", screen: "reminders", week: "", available: false }} />
      </FabProvider>,
    );
    expect(screen.getByRole("button", { name: "Голосовой ассистент Куби" })).toBeInTheDocument();
  });
});
