import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodMemberPrefs, FoodPrefs } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { useUpdateFoodPrefs, useUpdateMyFoodPrefs } from "./data";
import { Onboarding } from "./Onboarding";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useUpdateFoodPrefs: vi.fn(),
    useUpdateMyFoodPrefs: vi.fn(),
  };
});

const updatePrefsMock = vi.mocked(useUpdateFoodPrefs);
const updateMyPrefsMock = vi.mocked(useUpdateMyFoodPrefs);

function castMutation(mutateAsync: ReturnType<typeof vi.fn>): never {
  return { mutateAsync } as unknown as never;
}

function makePrefs(overrides: Partial<FoodPrefs> = {}): FoodPrefs {
  return {
    timezone: "Europe/Moscow",
    equipment: ["stove", "oven", "blender", "mixer"],
    meals: { days: [["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "dinner"], ["breakfast", "dinner"]] },
    servings: 2,
    servings_auto: true,
    weekday_max_min: 45,
    breakfast_max_min: 20,
      agent_planner: false,
      agent_configured: false,
    weekend_max_min: 90,
    cuisines_prefer: [],
    cuisines_avoid: [],
    aisle_order: [],
    onboarded_at: null,
    members: [],
    ...overrides,
  } as unknown as FoodPrefs;
}

function makeMyPrefs(overrides: Partial<FoodMemberPrefs> = {}): FoodMemberPrefs {
  return {
    allergens: [],
    never_ingredients: [],
    dislike_ingredients: [],
    notes: [],
    notify: { weekly: false, weekly_at: "sun 18:00", morning: false, morning_at: "08:00" },
    onboarded_at: null,
    ...overrides,
  } as unknown as FoodMemberPrefs;
}

beforeEach(() => {
  vi.clearAllMocks();
  updatePrefsMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  updateMyPrefsMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
});

describe("food onboarding", () => {
  it("skips through everything keeping defaults except the time zone", async () => {
    const savePrefs = vi.fn().mockResolvedValue({});
    const saveMine = vi.fn().mockResolvedValue({});
    updatePrefsMock.mockReturnValue(castMutation(savePrefs));
    updateMyPrefsMock.mockReturnValue(castMutation(saveMine));
    const onDone = vi.fn();
    renderWithHost(
      <Onboarding workspaceId="space-1" prefs={makePrefs()} myPrefs={makeMyPrefs()} onDone={onDone} />,
      makeFakeHost(),
    );

    expect(screen.getByText("Что на кухне")).toBeInTheDocument();

    // Every screen is skippable: four skips finish the survey without
    // storing any per-screen answer.
    for (let step = 0; step < 4; step += 1) {
      fireEvent.click(screen.getByRole("button", { name: "Пропустить" }));
    }

    await waitFor(() => expect(screen.getByRole("button", { name: "Перейти к неделе" })).toBeInTheDocument());

    expect(savePrefs).toHaveBeenCalledTimes(1);
    expect(savePrefs).toHaveBeenCalledWith({
      params: { path: { id: "space-1" } },
      body: { timezone: expect.any(String), onboarded: true },
    });
    expect(saveMine).toHaveBeenCalledTimes(1);
    expect(saveMine).toHaveBeenCalledWith({
      params: { path: { id: "space-1" } },
      body: { onboarded: true },
    });

    fireEvent.click(screen.getByRole("button", { name: "Перейти к неделе" }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("stores the answers of a screen on «Продолжить»", async () => {
    const savePrefs = vi.fn().mockResolvedValue({});
    updatePrefsMock.mockReturnValue(castMutation(savePrefs));
    renderWithHost(
      <Onboarding workspaceId="space-1" prefs={makePrefs()} myPrefs={makeMyPrefs()} onDone={vi.fn()} />,
      makeFakeHost(),
    );

    fireEvent.click(screen.getByRole("checkbox", { name: "Казан" }));
    fireEvent.click(screen.getByRole("button", { name: "Продолжить" }));

    await waitFor(() =>
      expect(savePrefs).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { equipment: ["stove", "oven", "blender", "mixer", "kazan"] },
      }),
    );
    expect(screen.getByText("Когда готовим")).toBeInTheDocument();
  });

  it("asks a second member only the personal questions", async () => {
    const savePrefs = vi.fn().mockResolvedValue({});
    const saveMine = vi.fn().mockResolvedValue({});
    updatePrefsMock.mockReturnValue(castMutation(savePrefs));
    updateMyPrefsMock.mockReturnValue(castMutation(saveMine));
    renderWithHost(
      <Onboarding
        workspaceId="space-1"
        prefs={makePrefs({ onboarded_at: "2026-01-01T00:00:00Z" })}
        myPrefs={makeMyPrefs()}
        onDone={vi.fn()}
      />,
      makeFakeHost(),
    );

    expect(screen.getByText("Ваши аллергии")).toBeInTheDocument();
    expect(screen.queryByText("Что на кухне")).not.toBeInTheDocument();
    const progress = screen.getByRole("progressbar");
    expect(progress).toHaveAttribute("aria-valuenow", "1");
    expect(progress).toHaveAttribute("aria-valuemax", "1");
    expect(progress).toHaveAttribute("aria-label", "Шаг 1 из 1");

    fireEvent.click(screen.getByRole("checkbox", { name: "молоко" }));
    fireEvent.click(screen.getByRole("button", { name: "Готово" }));

    await waitFor(() =>
      expect(saveMine).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { allergens: ["milk"] },
      }),
    );
    await waitFor(() =>
      expect(saveMine).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { onboarded: true },
      }),
    );
    expect(savePrefs).not.toHaveBeenCalled();
    expect(await screen.findByRole("button", { name: "Перейти к неделе" })).toBeInTheDocument();
  });
});
