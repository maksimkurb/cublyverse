import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { VoiceFab, reduceVoiceFabScroll, VOICE_FAB_TOP_THRESHOLD_PX, type VoiceFabScrollState } from "./VoiceFab";

const hoisted = vi.hoisted(() => ({ voice: true as boolean }));

vi.mock("../../auth/AuthProvider", () => ({
  useOptionalUser: () => ({ id: "user-1", features: { food_voice: hoisted.voice, livekit_voice: hoisted.voice } }),
}));

function scrollToY(y: number) {
  Object.defineProperty(window, "scrollY", { value: y, configurable: true });
  fireEvent.scroll(window);
}

describe("reduceVoiceFabScroll", () => {
  it("shows the FAB at the top of the page and hides it scrolling down", () => {
    let state: VoiceFabScrollState = { hidden: false, anchorY: 0 };
    state = reduceVoiceFabScroll(state, 200);
    expect(state.hidden).toBe(true);
    state = reduceVoiceFabScroll(state, 320);
    expect(state.hidden).toBe(true);
  });

  it("brings the FAB back scrolling up", () => {
    let state: VoiceFabScrollState = { hidden: true, anchorY: 320 };
    state = reduceVoiceFabScroll(state, 300);
    expect(state.hidden).toBe(false);
  });

  it("always shows the FAB near the top, even after scrolling down", () => {
    const state = reduceVoiceFabScroll({ hidden: true, anchorY: 400 }, VOICE_FAB_TOP_THRESHOLD_PX - 1);
    expect(state.hidden).toBe(false);
  });

  it("ignores small jitters around the anchor", () => {
    const shown: VoiceFabScrollState = { hidden: false, anchorY: 200 };
    expect(reduceVoiceFabScroll(shown, 204)).toEqual(shown);
    const hidden: VoiceFabScrollState = { hidden: true, anchorY: 200 };
    expect(reduceVoiceFabScroll(hidden, 196)).toEqual(hidden);
  });

  it("clamps negative scroll positions to the top", () => {
    expect(reduceVoiceFabScroll({ hidden: true, anchorY: 100 }, -20).hidden).toBe(false);
  });
});

describe("VoiceFab", () => {
  beforeEach(() => {
    hoisted.voice = true;
    Object.defineProperty(window, "scrollY", { value: 0, configurable: true });
  });

  it("renders one round FAB in the shell wrapper", async () => {
    const { container } = render(<VoiceFab workspaceId="space-1" screen="week" week="2026-12-14" />);
    const button = await screen.findByRole("button", { name: "Голосовой ввод" }, { timeout: 5000 });
    expect(button).toHaveClass("voice-mic--fab");
    expect(button).not.toHaveClass("voice-mic--fab--hidden");
    expect(container.querySelector(".food-voice-fab")).not.toBeNull();
  });

  it("renders nothing without the voice flag", () => {
    hoisted.voice = false;
    render(<VoiceFab workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.queryByRole("button", { name: /Голосовой ввод/ })).not.toBeInTheDocument();
  });

  it("hides the FAB on scroll down and returns it on scroll up", async () => {
    render(<VoiceFab workspaceId="space-1" screen="shop" week="2026-12-14" />);
    const button = await screen.findByRole("button", { name: "Голосовой ввод" });

    scrollToY(300);
    expect(button).toHaveClass("voice-mic--fab--hidden");
    expect(button).toHaveAttribute("tabindex", "-1");

    scrollToY(280);
    expect(button).not.toHaveClass("voice-mic--fab--hidden");
    expect(button).not.toHaveAttribute("tabindex");

    // Back at the very top it is visible again regardless of direction.
    scrollToY(500);
    expect(button).toHaveClass("voice-mic--fab--hidden");
    scrollToY(0);
    expect(button).not.toHaveClass("voice-mic--fab--hidden");
  });
});
