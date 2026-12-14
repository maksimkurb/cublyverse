import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodMemberPrefs, FoodPrefs } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useDeleteMyFoodNote,
  useFoodIngredients,
  useFoodPrefs,
  useMyFoodPrefs,
  useUpdateFoodPrefs,
  useUpdateMyFoodPrefs,
} from "./data";
import { SettingsPanel } from "./SettingsPanel";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useFoodPrefs: vi.fn(),
    useMyFoodPrefs: vi.fn(),
    useUpdateFoodPrefs: vi.fn(),
    useUpdateMyFoodPrefs: vi.fn(),
    useDeleteMyFoodNote: vi.fn(),
    useFoodIngredients: vi.fn(),
  };
});

const prefsMock = vi.mocked(useFoodPrefs);
const myPrefsMock = vi.mocked(useMyFoodPrefs);
const updatePrefsMock = vi.mocked(useUpdateFoodPrefs);
const updateMyPrefsMock = vi.mocked(useUpdateMyFoodPrefs);
const deleteNoteMock = vi.mocked(useDeleteMyFoodNote);
const ingredientsMock = vi.mocked(useFoodIngredients);

function castQuery<T>(value: unknown): T {
  return {
    data: value,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
  } as unknown as T;
}

function castMutation(mutateAsync: ReturnType<typeof vi.fn>): never {
  return { mutateAsync, isPending: false } as unknown as never;
}

function makePrefs(overrides: Partial<FoodPrefs> = {}): FoodPrefs {
  return {
    timezone: "Europe/Moscow",
    equipment: ["stove", "oven"],
    meals: { weekday: ["breakfast", "lunch", "dinner"], weekend: ["breakfast", "dinner"] },
    servings: 2,
    servings_auto: true,
    weekday_max_min: 45,
    breakfast_max_min: 20,
    weekend_max_min: 90,
    cuisines_prefer: [],
    cuisines_avoid: [],
    aisle_order: ["bread", "meat_fish", "dairy", "grocery", "frozen", "other", "produce"],
    onboarded_at: "2026-01-01T00:00:00Z",
    members: [
      {
        user_id: "user-2",
        display_name: "Аня",
        allergens: ["milk"],
        never_ingredients: [],
        dislike_ingredients: [],
        never: [],
        dislike: [],
      },
    ],
    ...overrides,
  } as unknown as FoodPrefs;
}

function makeMyPrefs(overrides: Partial<FoodMemberPrefs> = {}): FoodMemberPrefs {
  return {
    allergens: [],
    never_ingredients: [],
    dislike_ingredients: [],
    never: [],
    dislike: [],
    notes: [],
    notify: { weekly: false, weekly_at: "sun 18:00", morning: false, morning_at: "08:00" },
    onboarded_at: "2026-01-01T00:00:00Z",
    ...overrides,
  } as unknown as FoodMemberPrefs;
}

beforeEach(() => {
  vi.clearAllMocks();
  prefsMock.mockReturnValue(castQuery(makePrefs()));
  myPrefsMock.mockReturnValue(castQuery(makeMyPrefs()));
  updatePrefsMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  updateMyPrefsMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  deleteNoteMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue(undefined)));
  ingredientsMock.mockReturnValue(castQuery([]));
});

describe("food settings", () => {
  it("shows the grouped root with current values and opens a subpage", () => {
    renderWithHost(<SettingsPanel workspaceId="space-1" />, makeFakeHost());

    expect(screen.getByRole("button", { name: /Посуда.*Плита/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Не ем и не люблю.*не ем: 0/ })).toBeInTheDocument();

    window.history.pushState(null, "", "/app/food/settings");
    fireEvent.click(screen.getByRole("button", { name: /Порядок отделов/ }));
    expect(window.location.pathname).toBe("/app/food/settings/aisles");
  });

  it("shows my remembered note and forgets it", async () => {
    const gone = vi.fn().mockResolvedValue(undefined);
    deleteNoteMock.mockReturnValue(castMutation(gone));
    myPrefsMock.mockReturnValue(
      castQuery(
        makeMyPrefs({
          notes: [
            { id: "note-1", text: "плов на бёдрах — жирно", tags: ["fatty"], source: "voice", at: "2026-12-01T10:00:00Z" },
          ],
        }),
      ),
    );
    const host = makeFakeHost();
    renderWithHost(<SettingsPanel workspaceId="space-1" section="notes" />, host);

    expect(screen.getByText("плов на бёдрах — жирно")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Забыть заметку: плов на бёдрах — жирно" }));
    expect(host.showConfirm).toHaveBeenCalled();
    await waitFor(() =>
      expect(gone).toHaveBeenCalledWith({ params: { path: { id: "space-1", nid: "note-1" } } }),
    );
  });

  it("shows the members diets read-only", () => {
    renderWithHost(<SettingsPanel workspaceId="space-1" section="members" />, makeFakeHost());

    expect(screen.getByText("Аня")).toBeInTheDocument();
  });

  it("never shows other members' notes", () => {
    myPrefsMock.mockReturnValue(
      castQuery(
        makeMyPrefs({
          notes: [{ id: "note-1", text: "моя заметка", tags: [], source: "ui", at: "2026-12-01T10:00:00Z" }],
        }),
      ),
    );
    renderWithHost(<SettingsPanel workspaceId="space-1" section="notes" />, makeFakeHost());

    // Their notes have no place on this screen — the API never returns them.
    expect(screen.getByText("моя заметка")).toBeInTheDocument();
    const notes = screen.getByRole("list", { name: "Мои запомненные заметки" });
    expect(within(notes).getAllByRole("listitem")).toHaveLength(1);
  });

  it("keeps notifications off by default and saves the weekday and time", async () => {
    const save = vi.fn().mockResolvedValue({});
    updateMyPrefsMock.mockReturnValue(castMutation(save));
    renderWithHost(<SettingsPanel workspaceId="space-1" section="notify" />, makeFakeHost());

    expect(screen.getByText("Оба напоминания выключены.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("switch", { name: "План на неделю готов" }));
    fireEvent.change(screen.getByLabelText("День недели"), { target: { value: "wed" } });
    fireEvent.change(screen.getByLabelText("Время"), { target: { value: "19:30" } });

    const saveButtons = screen.getAllByRole("button", { name: "Сохранить" });
    fireEvent.click(saveButtons[saveButtons.length - 1]);

    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { notify: { weekly: true, weekly_at: "wed 19:30", morning: false, morning_at: "08:00" } },
      }),
    );
  });

  it("saves the morning time", async () => {
    const save = vi.fn().mockResolvedValue({});
    updateMyPrefsMock.mockReturnValue(castMutation(save));
    renderWithHost(<SettingsPanel workspaceId="space-1" section="notify" />, makeFakeHost());

    fireEvent.click(screen.getByRole("switch", { name: "Что сегодня готовим" }));
    const times = screen.getAllByLabelText("Время");
    fireEvent.change(times[times.length - 1], { target: { value: "07:30" } });

    const saveButtons = screen.getAllByRole("button", { name: "Сохранить" });
    fireEvent.click(saveButtons[saveButtons.length - 1]);

    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { notify: { weekly: false, weekly_at: "sun 18:00", morning: true, morning_at: "07:30" } },
      }),
    );
  });

  it("moves an aisle and saves the order", async () => {
    const save = vi.fn().mockResolvedValue({});
    updatePrefsMock.mockReturnValue(castMutation(save));
    renderWithHost(<SettingsPanel workspaceId="space-1" section="aisles" />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Выше: Молочные продукты и яйца" }));

    const saveButtons = within(screen.getByRole("region", { name: "Порядок отделов" })).getByRole("button", {
      name: "Сохранить",
    });
    fireEvent.click(saveButtons);

    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { aisle_order: ["bread", "dairy", "meat_fish", "grocery", "frozen", "other", "produce"] },
      }),
    );
  });

  it("shows diet lists by name", () => {
    myPrefsMock.mockReturnValue(
      castQuery(
        makeMyPrefs({
          never_ingredients: ["id-beet"],
          dislike_ingredients: ["id-milk"],
          never: [{ id: "id-beet", name: "Свёкла", aisle: "produce", default_qty: null, default_unit: null, suggestions: [] }],
          dislike: [{ id: "id-milk", name: "Молоко", aisle: "dairy", default_qty: 1, default_unit: "l", suggestions: [] }],
        }),
      ),
    );
    renderWithHost(<SettingsPanel workspaceId="space-1" section="diet" />, makeFakeHost());

    expect(screen.getByText("Свёкла")).toBeInTheDocument();
    expect(screen.getByText("Молоко")).toBeInTheDocument();
    expect(screen.queryByText(/Не ем: 1/)).not.toBeInTheDocument();
  });

  it("adds an ingredient from the dictionary picker", async () => {
    const save = vi.fn().mockResolvedValue({});
    updateMyPrefsMock.mockReturnValue(castMutation(save));
    ingredientsMock.mockImplementation(((_spaceId: string, q: string) => {
      if (q.trim() === "свек") {
        return castQuery([{ id: "id-beet", name: "Свёкла", aisle: "produce", default_qty: null, default_unit: null, suggestions: [] }]);
      }
      return castQuery([]);
    }) as unknown as typeof useFoodIngredients);
    renderWithHost(<SettingsPanel workspaceId="space-1" section="diet" />, makeFakeHost());

    fireEvent.change(screen.getByLabelText("Добавить в «не ем»"), { target: { value: "свек" } });

    const add = await screen.findByRole("button", { name: "Выбрать Свёкла" });
    fireEvent.click(add);

    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { never_ingredients: ["id-beet"] },
      }),
    );
  });

  it("removes a single entry", async () => {
    const save = vi.fn().mockResolvedValue({});
    updateMyPrefsMock.mockReturnValue(castMutation(save));
    myPrefsMock.mockReturnValue(
      castQuery(
        makeMyPrefs({
          never_ingredients: ["id-beet"],
          never: [{ id: "id-beet", name: "Свёкла", aisle: "produce", default_qty: null, default_unit: null, suggestions: [] }],
        }),
      ),
    );
    renderWithHost(<SettingsPanel workspaceId="space-1" section="diet" />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Убрать из «не ем»: Свёкла" }));

    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { never_ingredients: [] },
      }),
    );
  });

  it("never shows other members' lists for editing", () => {
    prefsMock.mockReturnValue(
      castQuery(
        makePrefs({
          members: [
            {
              user_id: "user-2",
              display_name: "Аня",
              allergens: [],
              never_ingredients: ["id-stranger"],
              dislike_ingredients: [],
              never: [{ id: "id-stranger", name: "Чужой продукт", aisle: "other", default_qty: null, default_unit: null, suggestions: [] }],
              dislike: [],
            },
          ],
        }),
      ),
    );
    renderWithHost(<SettingsPanel workspaceId="space-1" section="members" />, makeFakeHost());

    // Аня's diet is visible in the members block, but there is no editor for it.
    expect(screen.getByText(/Чужой продукт/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Убрать из «не ем»: Чужой продукт" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Добавить Чужой продукт" })).not.toBeInTheDocument();
  });
});
