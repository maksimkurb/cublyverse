import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactElement } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  navigate: vi.fn(),
  createWish: vi.fn(async () => ({ id: "new-wish" })),
  deleteWish: vi.fn(async () => undefined),
  adjustStock: vi.fn(async () => ({})),
  deleteReminder: vi.fn(async () => undefined),
  apiGet: vi.fn(),
  markBought: vi.fn(async () => ({})),
  shortage: vi.fn(async () => []),
  updateReminder: vi.fn(async () => ({})),
  shoppingBought: vi.fn(async () => ({})),
  undoPantry: vi.fn(async () => ({ already_undone: false, undone: 3, skipped: [] as string[] })),
  refreshFood: vi.fn(),
  remindersData: [] as unknown[],
}));

vi.mock("../../router/router", () => ({ navigate: mocks.navigate }));
vi.mock("../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/client")>();
  return { ...actual, api: { GET: mocks.apiGet } };
});
vi.mock("../../features/craft/data", () => ({
  useDeleteWish: () => ({ mutateAsync: mocks.deleteWish }),
  useAdjustCraftStock: () => ({ mutateAsync: mocks.adjustStock }),
  useCreateWish: () => ({ mutateAsync: mocks.createWish }),
  useMarkWishBought: () => ({ mutateAsync: mocks.markBought }),
  useShortageToWishlist: () => ({ mutateAsync: mocks.shortage }),
}));
vi.mock("../../features/reminders/data", async () => {
  const actual = await vi.importActual<typeof import("../../features/reminders/data")>("../../features/reminders/data");
  return {
    ...actual,
    useRemindersQuery: () => ({ data: mocks.remindersData }),
    useSetReminderEnabled: () => ({ mutateAsync: mocks.updateReminder }),
    useDeleteReminder: () => ({ mutateAsync: mocks.deleteReminder }),
  };
});
vi.mock("../../features/food/data", () => ({
  newOpId: () => "op-1",
  useFoodRecipe: () => ({ data: { image_proxy_url: "/api/v1/images?u=x&s=y", kcal: 520, protein: 32, fat: 18, carbs: 58 } }),
  useSetFoodShoppingBought: () => ({ mutateAsync: mocks.shoppingBought }),
  useUndoFoodPantryBatch: () => ({ mutateAsync: mocks.undoPantry }),
  useRefreshFood: () => mocks.refreshFood,
}));

import { AssistantCard, CardBody, CardThumb } from "./AssistantCard";
import { ItemList, ProjectCard, ProjectList, StockChange, StockCheck, WishAdded, WishList } from "./craftCards";
import { CardEnvContext, type ToolCardProps } from "./env";
import * as fx from "./fixtures";
import { PantryList, PantryUpdate, PlanWeek, RecipeCard, RecipeList, ShoppingList, dayLabel } from "./foodCards";
import { ProfileToken } from "./profileCards";
import { ActionDone, ReminderCard, ReminderList } from "./reminderCards";
import type { Rec } from "./shapes";
import { IconBox } from "../../ui/icons";

function show(ui: ReactElement, close = vi.fn()) {
  return render(
    <CardEnvContext.Provider value={{ workspaceId: "ws-1", close }}>{ui}</CardEnvContext.Provider>,
  );
}

function props(toolName: string, data: unknown, args: Rec = {}): ToolCardProps {
  return { toolName, args, data: data as Rec };
}

function footer(container: HTMLElement): HTMLElement | null {
  return container.querySelector(".cv-card__foot");
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.remindersData = [];
});

describe("AssistantCard anatomy", () => {
  it("renders header, body and a footer of at most two buttons in one row", () => {
    const { container } = render(
      <AssistantCard
        state="info"
        icon={IconBox}
        title="Заголовок"
        subtitle="Подзаголовок"
        actions={[
          { label: "Раз", onClick: () => {} },
          { label: "Два", onClick: () => {} },
          { label: "Три", onClick: () => {} },
        ]}
      >
        <p>тело</p>
      </AssistantCard>,
    );
    expect(container.querySelector(".cv-card__head")).not.toBeNull();
    expect(container.querySelector(".cv-card__icon")).not.toBeNull();
    const bar = footer(container);
    expect(bar).not.toBeNull();
    const buttons = within(bar as HTMLElement).getAllByRole("button");
    expect(buttons).toHaveLength(2);
    expect(buttons[0].className).toContain("cv-btn--primary");
    expect(buttons[1].className).toContain("cv-btn--outline");
  });

  it("has no footer without actions and a single button is the only one", () => {
    const none = render(<AssistantCard state="info" icon={IconBox} title="Без кнопок" />);
    expect(footer(none.container)).toBeNull();
    const one = render(<AssistantCard state="info" icon={IconBox} title="Одна" actions={[{ label: "Открыть", onClick: () => {} }]} />);
    expect(within(footer(one.container) as HTMLElement).getAllByRole("button")).toHaveLength(1);
  });

  it("marks its state and tells a screen reader when the title changes", () => {
    const view = render(<AssistantCard state="ask" title="Добавить в покупки?" />);
    const card = screen.getByRole("region", { name: "Добавить в покупки?" });
    expect(card.getAttribute("data-state")).toBe("ask");
    const live = card.querySelector("[aria-live]") as HTMLElement;
    expect(live.textContent).toBe("");
    const asked = card.querySelector(".cv-card__icon")?.innerHTML;
    view.rerender(<AssistantCard state="done" title="Добавлено в покупки" />);
    expect(card.getAttribute("data-state")).toBe("done");
    expect(live.textContent).toBe("Добавлено в покупки");
    // The state shows by the icon too, not only by words or colour.
    const done = card.querySelector(".cv-card__icon")?.innerHTML;
    view.rerender(<AssistantCard state="done" mark="cancelled" title="Не добавлено" />);
    const cancelled = card.querySelector(".cv-card__icon")?.innerHTML;
    view.rerender(<AssistantCard state="done" mark="undone" title="Возвращено, как было" />);
    const undone = card.querySelector(".cv-card__icon")?.innerHTML;
    expect(new Set([asked, done, cancelled, undone]).size).toBe(4);
  });

  it("shows the first 6 rows and expands the rest in place", () => {
    const blocks = Array.from({ length: 9 }, (_, i) => ({ key: `r${i}`, row: <span>строка {i}</span> }));
    render(<CardBody blocks={blocks} />);
    expect(screen.getAllByText(/строка/)).toHaveLength(6);
    fireEvent.click(screen.getByRole("button", { name: "Ещё 3" }));
    expect(screen.getAllByText(/строка/)).toHaveLength(9);
    expect(screen.queryByRole("button", { name: /Ещё/ })).toBeNull();
  });

  it("hides a band whose rows are all collapsed", () => {
    const blocks = [
      ...Array.from({ length: 6 }, (_, i) => ({ key: `a${i}`, row: <span>а{i}</span> })),
      { band: "Скрытая секция" },
      { key: "b0", row: <span>б0</span> },
    ];
    render(<CardBody blocks={blocks} />);
    expect(screen.queryByText("Скрытая секция")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Ещё 1" }));
    expect(screen.getByText("Скрытая секция")).toBeTruthy();
  });

  it("draws a photo when there is one and a colour circle otherwise", () => {
    const photo = render(<CardThumb imageUrl="https://img.example/a.jpg" colorHex="#112233" />);
    expect(photo.container.querySelector(".cv-card__img img")).not.toBeNull();
    expect(photo.container.querySelector(".cv-card__dot")).toBeNull();
    const dot = render(<CardThumb colorHex="#112233" />);
    expect(dot.container.querySelector(".cv-card__dot")).not.toBeNull();
    const unsafe = render(<CardThumb imageUrl="javascript:alert(1)" />);
    expect(unsafe.container.querySelector("img")).toBeNull();
    const none = render(<CardThumb />);
    expect(none.container.firstChild).toBeNull();
  });

  it("falls back to the colour circle when the photo fails to load", () => {
    const { container } = render(<CardThumb imageUrl="https://img.example/a.jpg" colorHex="#112233" />);
    fireEvent.error(container.querySelector("img") as HTMLImageElement);
    expect(container.querySelector(".cv-card__img")).toBeNull();
    expect(container.querySelector(".cv-card__dot")).not.toBeNull();
  });
});

describe("craft cards", () => {
  it("StockCheck lists statuses, picks image vs swatch and adds the missing to the wish list", async () => {
    const { container } = show(<StockCheck {...props("craft_stock_check", fx.stockCheck)} />);
    expect(screen.getByText("Проверка склада")).toBeTruthy();
    expect(screen.getByText("4 позиции · 1 в наличии")).toBeTruthy();
    for (const label of ["есть", "нет", "не найдено", "неоднозначно"]) {
      expect(screen.getByText(label)).toBeTruthy();
    }
    // the red one has a photo, the blue one only a colour
    expect(container.querySelectorAll(".cv-card__img img")).toHaveLength(1);
    expect(container.querySelectorAll(".cv-card__dot")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Недостающие в закупки" }));
    await waitFor(() => expect(mocks.createWish).toHaveBeenCalledTimes(1));
    expect(mocks.createWish).toHaveBeenCalledWith({
      params: { path: { id: "ws-1" } },
      body: { catalog_item_id: "22222222-2222-4222-8222-222222222222", priority: 0 },
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Вернуть" })).toBeTruthy());
  });

  it("StockCheck has no footer when nothing is missing", () => {
    const data = { results: [fx.stockCheck.results[0]] };
    const { container } = show(<StockCheck {...props("craft_stock_check", data)} />);
    expect(footer(container)).toBeNull();
  });

  it("WishAdded handles the batch and the single result and opens the purchases", () => {
    const many = show(<WishAdded {...props("craft_wishlist_add_many", fx.wishAddedMany)} />);
    expect(screen.getByText("Добавлено в закупки")).toBeTruthy();
    expect(screen.getByText("добавлено")).toBeTruthy();
    expect(screen.getByText("уже в списке")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Открыть закупки" }));
    expect(mocks.navigate).toHaveBeenCalledWith("/craft?tab=purchases");
    many.unmount();
    show(<WishAdded {...props("craft_wishlist_add", fx.wishSingle)} />);
    expect(screen.getByText("Бисер 46102")).toBeTruthy();
    expect(screen.getByText("5 г")).toBeTruthy();
  });

  it("StockCheck says how many were added and takes them back", async () => {
    show(<StockCheck {...props("craft_stock_check", fx.stockCheck)} />);
    fireEvent.click(screen.getByRole("button", { name: "Недостающие в закупки" }));
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Добавлено в закупки: 1"));
    mocks.apiGet.mockResolvedValueOnce({ data: [{ id: "new-wish", status: "wanted", catalog_item_id: "x" }] });
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Возвращено, как было"));
    expect(mocks.deleteWish).toHaveBeenCalledWith({ params: { path: { id: "ws-1", wish_id: "new-wish" } } });
    expect(screen.getByRole("button", { name: "Недостающие в закупки" })).toBeTruthy();
  });

  it("WishAdded removes only the new wishes that are still wanted", async () => {
    mocks.apiGet.mockResolvedValueOnce({
      data: [{ id: "w-1", status: "wanted", catalog_item_id: "22222222-2222-4222-8222-222222222222" }],
    });
    const batch = show(<WishAdded {...props("craft_wishlist_add_many", fx.wishAddedMany)} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Возвращено, как было" })).toBeTruthy());
    // «Уже в списке» was not created by this card and stays.
    expect(mocks.deleteWish).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", { name: "Вернуть" })).toBeNull();
    batch.unmount();

    mocks.deleteWish.mockClear();
    mocks.apiGet.mockResolvedValueOnce({ data: [{ id: fx.wishSingle.id, status: "bought", catalog_item_id: "" }] });
    show(<WishAdded {...props("craft_wishlist_add", fx.wishSingle)} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Вернуть не получилось" })).toBeTruthy());
    expect(screen.getByText(/Уже меняли после этого: Бисер 46102/)).toBeTruthy();
    expect(mocks.deleteWish).not.toHaveBeenCalled();
  });

  it("WishAdded offers no undo when nothing was added", () => {
    const data = { results: [fx.wishAddedMany.results[1]] };
    show(<WishAdded {...props("craft_wishlist_add_many", data)} />);
    expect(screen.getByRole("region", { name: "Уже в закупках" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Вернуть" })).toBeNull();
  });

  it("StockChange undoes an adjustment only while the quantity is the card's", async () => {
    const id = fx.stockEntry.item.id;
    mocks.apiGet.mockResolvedValueOnce({ data: [{ item: { id }, qty: 4 }] });
    show(<StockChange {...props("craft_stock_adjust", fx.stockEntry, { delta: -3 })} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Остаток уже меняли"));
    expect(mocks.adjustStock).not.toHaveBeenCalled();

    mocks.apiGet.mockResolvedValueOnce({ data: [{ item: { id }, qty: 9 }] });
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Возвращено, как было" })).toBeTruthy());
    expect(mocks.adjustStock).toHaveBeenCalledWith({
      params: { path: { id: "ws-1", item_id: id } },
      body: { delta: 3, reason: "Отмена из чата" },
    });
  });

  it("opening a screen closes the chat sheet", () => {
    const close = vi.fn();
    show(<WishAdded {...props("craft_wishlist_add", fx.wishSingle)} />, close);
    fireEvent.click(screen.getByRole("button", { name: "Открыть закупки" }));
    expect(close).toHaveBeenCalled();
  });

  it("WishList groups by status, shows price and priority and marks a row bought", async () => {
    const { container } = show(<WishList {...props("craft_wishlist_list", fx.wishList)} />);
    expect(screen.getByText("Нужно купить")).toBeTruthy();
    expect(screen.getByText("Заказано")).toBeTruthy();
    expect(screen.getByText("Куплено")).toBeTruthy();
    expect(screen.getByText("важно")).toBeTruthy();
    expect(screen.getByText(/120 RUB/)).toBeTruthy();
    const box = screen.getByRole("checkbox", { name: "Куплено: Бисер 46102" });
    expect(box.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(box);
    await waitFor(() => expect(mocks.markBought).toHaveBeenCalledTimes(1));
    expect(mocks.markBought).toHaveBeenCalledWith({
      params: { path: { id: "ws-1", wish_id: "44444444-4444-4444-8444-444444444444" } },
      body: { add_to_stock: false },
    });
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Куплено: Бисер 46102" }).getAttribute("aria-checked")).toBe("true"));
    expect(container.querySelectorAll(".cv-card__row--done").length).toBeGreaterThanOrEqual(2);
    expect(screen.getByRole("button", { name: "Открыть" })).toBeTruthy();
  });

  it("ItemList offers «Всё в закупки» only for a low-stock listing", async () => {
    const plain = show(<ItemList {...props("craft_inventory_list", fx.inventory)} />);
    expect(screen.getByText("Склад")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Всё в закупки" })).toBeNull();
    plain.unmount();
    show(<ItemList {...props("craft_inventory_list", fx.inventory, { max_qty: 3 })} />);
    fireEvent.click(screen.getByRole("button", { name: "Всё в закупки" }));
    await waitFor(() => expect(mocks.createWish).toHaveBeenCalledTimes(2));
  });

  it("ItemList titles a catalogue search «Найдено»", () => {
    show(<ItemList {...props("craft_catalog_search", fx.catalog)} />);
    expect(screen.getByText("Найдено")).toBeTruthy();
    expect(screen.getByText("0 г")).toBeTruthy();
  });

  it("StockChange shows before → after for an adjustment and the reason", () => {
    show(<StockChange {...props("craft_stock_adjust", fx.stockEntry, { delta: -3, reason: "Колье" })} />);
    expect(screen.getByRole("region", { name: "Склад обновлён: −3 г" })).toBeTruthy();
    expect(screen.getByText("12 г → 9 г")).toBeTruthy();
    expect(screen.getByText("Колье")).toBeTruthy();
  });

  it("StockChange shows only the new quantity for a set and a removal row", () => {
    const set = show(<StockChange {...props("craft_stock_set", fx.stockEntry)} />);
    expect(screen.getByRole("region", { name: "Склад обновлён: теперь 9 г" })).toBeTruthy();
    // The previous quantity is unknown: nothing to go back to.
    expect(screen.queryByRole("button", { name: "Вернуть" })).toBeNull();
    set.unmount();
    show(<StockChange {...props("craft_stock_remove", { item_id: "x", removed: true }, { manufacturer: "DMC", article: "310" })} />);
    expect(screen.getByText("DMC 310")).toBeTruthy();
    expect(screen.getByRole("region", { name: "Убрано из запасов" })).toBeTruthy();
    expect(screen.getByText("убрано")).toBeTruthy();
  });

  it("ProjectCard shows progress, shortage and two footer buttons that work", async () => {
    const { container } = show(<ProjectCard {...props("craft_project_get", fx.project)} />);
    expect(screen.getByText("Колье «Море»")).toBeTruthy();
    expect(screen.getByText("2 материала · не хватает 1")).toBeTruthy();
    expect(screen.getAllByText("2 / 5")).toHaveLength(2);
    expect(screen.getByText("−3")).toBeTruthy();
    expect(container.querySelectorAll(".cv-card__bar")).toHaveLength(2);
    expect(within(footer(container) as HTMLElement).getAllByRole("button")).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "В закупки" }));
    await waitFor(() => expect(mocks.shortage).toHaveBeenCalledWith({ params: { path: { id: "ws-1", project_id: "77777777-7777-4777-8777-777777777777" } } }));
    fireEvent.click(screen.getByRole("button", { name: "Открыть" }));
    expect(mocks.navigate).toHaveBeenCalledWith("/craft?tab=projects");
  });

  it("ProjectCard without shortage has the single «Открыть» button", () => {
    const data = { ...fx.project, materials: [fx.project.materials[0]] };
    const { container } = show(<ProjectCard {...props("craft_project_get", data)} />);
    expect(within(footer(container) as HTMLElement).getAllByRole("button")).toHaveLength(1);
  });

  it("ProjectList lists the projects with material counts", () => {
    show(<ProjectList {...props("craft_project_list", fx.projectList)} />);
    expect(screen.getByText("Проекты")).toBeTruthy();
    expect(screen.getByText("2 материала")).toBeTruthy();
    expect(screen.getByText("0 материалов")).toBeTruthy();
  });

  it("ProjectList of a fresh project is titled «Проект создан»", () => {
    show(<ProjectList {...props("craft_project_create", fx.projectList.projects[0])} />);
    expect(screen.getByText("Проект создан")).toBeTruthy();
  });
});

describe("reminder cards", () => {
  it("ReminderCard describes the schedule and toggles through the app API", async () => {
    mocks.remindersData = [{ ...fx.reminder, schedule_days: [1, 3, 5], schedule_kind: "weekly", timezone: "Europe/Moscow", time: "09:30", month_week_position: null, month_weekday: null, end_kind: "none", end_date: null, end_count: null, repeat_minutes: 10, enabled: true, next_due_at: null, start_date: "2026-12-21" }];
    const { container } = show(<ReminderCard {...props("reminders_create", fx.reminder)} />);
    expect(screen.getByText("Напоминание создано")).toBeTruthy();
    expect(screen.getByText("Выпить таблетку")).toBeTruthy();
    expect(screen.getByText(/каждую неделю по пн, ср, пт/)).toBeTruthy();
    expect(screen.getByText("каждые 10 мин")).toBeTruthy();
    expect(within(footer(container) as HTMLElement).getAllByRole("button").map((b) => b.textContent)).toEqual([
      "Вернуть",
      "Изменить",
    ]);
    fireEvent.click(screen.getByRole("button", { name: "Изменить" }));
    expect(mocks.navigate).toHaveBeenCalledWith("/reminders");
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Возвращено, как было" })).toBeTruthy());
    expect(mocks.deleteReminder).toHaveBeenCalledWith({ params: { path: { id: fx.reminder.id } } });
    expect(footer(container)).toBeNull();
  });

  it("ReminderCard of an edit toggles and offers no undo", async () => {
    mocks.remindersData = [{ ...fx.reminder, schedule_days: [1, 3, 5], schedule_kind: "weekly", timezone: "Europe/Moscow", time: "09:30", month_week_position: null, month_weekday: null, end_kind: "none", end_date: null, end_count: null, repeat_minutes: 10, enabled: true, next_due_at: null, start_date: "2026-12-21" }];
    show(<ReminderCard {...props("reminders_update", fx.reminder)} />);
    expect(screen.queryByRole("button", { name: "Вернуть" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Отключить" }));
    await waitFor(() => expect(mocks.updateReminder).toHaveBeenCalledTimes(1));
    const call = mocks.updateReminder.mock.calls[0] as unknown as [{ params: unknown; body: unknown }];
    // Only the switch travels: the rule must not be resent from an old copy.
    expect(call[0].body).toEqual({ enabled: false });
    await waitFor(() => expect(screen.getByRole("button", { name: "Включить" })).toBeTruthy());
  });

  it("ReminderCard titles update and get differently", () => {
    const a = show(<ReminderCard {...props("reminders_update", fx.reminder)} />);
    expect(screen.getByText("Напоминание изменено")).toBeTruthy();
    a.unmount();
    show(<ReminderCard {...props("reminders_get", fx.reminder)} />);
    expect(screen.getByText("Напоминание")).toBeTruthy();
  });

  it("ReminderList shows on/off pills", () => {
    show(<ReminderList {...props("reminders_list", fx.reminderList)} />);
    expect(screen.getByText("2 · 1 включено")).toBeTruthy();
    expect(screen.getByText("включено")).toBeTruthy();
    expect(screen.getByText("выключено")).toBeTruthy();
  });

  it("ActionDone confirms complete and delete", () => {
    const a = show(<ActionDone {...props("reminders_complete", fx.reminder)} />);
    expect(screen.getByText("Отмечено выполненным")).toBeTruthy();
    a.unmount();
    show(<ActionDone {...props("reminders_delete", { id: "x", deleted: true })} />);
    expect(screen.getByText("Напоминание удалено")).toBeTruthy();
  });
});

describe("food cards", () => {
  it("RecipeList shows minutes, kcal, rating and the home bar", () => {
    show(<RecipeList {...props("food_recipe_search", fx.recipeSearch)} />);
    expect(screen.getByText("90 мин · 380 ккал · ★ 4.8")).toBeTruthy();
    expect(screen.getByText("дома 8 из 10 продуктов")).toBeTruthy();
    fireEvent.click(screen.getByText("Борщ"));
    expect(mocks.navigate).toHaveBeenCalledWith("/food/recipe/rec-1");
  });

  it("RecipeCard shows every ingredient and every step, the photo and the nutrition line", () => {
    const { container } = show(<RecipeCard {...props("food_recipe_get", fx.recipeGet)} />);
    expect(screen.getByText("60 мин · 4 порции")).toBeTruthy();
    expect(container.querySelector(".cv-card__photo")).not.toBeNull();
    expect(screen.getByText("На порцию: 520 ккал · белки 32 · жиры 18 · углеводы 58 г")).toBeTruthy();
    expect(container.querySelectorAll(".cv-card__ingredient")).toHaveLength(3);
    expect(container.querySelectorAll(".cv-card__step")).toHaveLength(12);
    expect(screen.getByText(/Шаг 12:/)).toBeTruthy();
    expect(screen.getByText("500 г")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Ещё/ })).toBeNull();
    expect(within(footer(container) as HTMLElement).getAllByRole("button")).toHaveLength(1);
  });

  it("RecipeCard splits plain-text steps into paragraphs", () => {
    const data = { ...fx.recipeGet, steps: ["Нарежьте.\nВарите час.\n\nПодавайте."] };
    const { container } = show(<RecipeCard {...props("food_recipe_get", data)} />);
    expect(container.querySelectorAll(".cv-card__step")).toHaveLength(3);
  });

  it("PlanWeek puts a band per day and marks cooked dishes", () => {
    show(<PlanWeek {...props("food_plan_get", fx.planGet)} />);
    expect(screen.getByText("Пн 21")).toBeTruthy();
    expect(screen.getByText("Вт 22")).toBeTruthy();
    expect(screen.getByText("готово")).toBeTruthy();
    expect(screen.getByText("Завтрак")).toBeTruthy();
    expect(dayLabel("не дата")).toBe("не дата");
  });

  it("PlanWeek shows the candidates of one slot with a «замена» pill", () => {
    show(<PlanWeek {...props("food_plan_suggest", fx.planSuggest)} />);
    expect(screen.getByText("Варианты в план")).toBeTruthy();
    expect(screen.getByText("Гречка с грибами")).toBeTruthy();
    expect(screen.getByText("замена")).toBeTruthy();
    expect(screen.getByText("30 мин")).toBeTruthy();
  });

  it("ShoppingList dims bought rows, hides hidden ones and ticks through the app API", async () => {
    const { container } = show(<ShoppingList {...props("food_shopping_list", fx.shopping)} />);
    expect(screen.queryByText("Скрытое")).toBeNull();
    expect(screen.getByText("Нужно купить")).toBeTruthy();
    expect(container.querySelectorAll(".cv-card__row--done")).toHaveLength(1);
    expect(screen.getByRole("checkbox", { name: "Куплено: Хлеб" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Молоко" }));
    await waitFor(() => expect(mocks.shoppingBought).toHaveBeenCalledWith({
      params: { path: { id: "ws-1", key: "milk" } },
      body: { bought: true, op_id: "op-1" },
    }));
    await waitFor(() => expect(container.querySelectorAll(".cv-card__row--done")).toHaveLength(2));
  });

  it("PantryList groups by place and flags low and finished products", () => {
    show(<PantryList {...props("food_pantry_list", fx.pantry)} />);
    expect(screen.getByText("Холодильник")).toBeTruthy();
    expect(screen.getByText("мало")).toBeTruthy();
    expect(screen.getByText("закончилось")).toBeTruthy();
  });
});

describe("profile card", () => {
  it("ProfileToken shows the secret once in a copyable box", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const { container } = show(<ProfileToken {...props("profile_token_create", fx.tokenCreated)} />);
    expect(screen.getByText("Токен создан")).toBeTruthy();
    expect(screen.getByText("cv_pat_ab12cdef0123456789")).toBeTruthy();
    expect(screen.getByText("Показывается один раз")).toBeTruthy();
    expect(within(footer(container) as HTMLElement).getAllByRole("button")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Скопировать" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("cv_pat_ab12cdef0123456789"));
  });
});

describe("food_pantry_update", () => {
  const data = {
    batch_id: "b-1",
    unchanged: 2,
    added: [{ id: "a", name: "Сыр", level: "have", location: "fridge" }],
    changed: [
      {
        before: { id: "b", name: "Бананы", qty: 4, unit: "pcs", level: "have", location: "fridge" },
        after: { id: "b", name: "Бананы", qty: 2, unit: "pcs", level: "have", location: "fridge" },
      },
      {
        before: { id: "c", name: "Молоко", level: "have", location: "pantry" },
        after: { id: "c", name: "Молоко", level: "low", location: "fridge" },
      },
    ],
    removed: [{ id: "d", name: "Кефир", level: "have", location: "fridge" }],
  };

  it("shows only the changes and refreshes the pantry", () => {
    show(<PantryUpdate {...props("food_pantry_update", data)} />);
    expect(screen.getByRole("region", { name: "«Дома» обновлено" })).toBeTruthy();
    expect(screen.getByText("Добавлено")).toBeTruthy();
    expect(screen.getByText("Изменено")).toBeTruthy();
    expect(screen.getByText("4 → 2 шт")).toBeTruthy();
    expect(screen.getByText("есть → мало · Шкаф → Холодильник")).toBeTruthy();
    expect(screen.getByText("Кефир").closest(".cv-card__row")?.className).toContain("cv-card__row--done");
    expect(screen.getByText("Без изменений: 2")).toBeTruthy();
    expect(mocks.refreshFood).toHaveBeenCalled();
  });

  it("undoes the batch", async () => {
    show(<PantryUpdate {...props("food_pantry_update", data)} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Возвращено, как было" })).toBeTruthy());
    expect(mocks.undoPantry).toHaveBeenCalledWith({ params: { path: { id: "ws-1", bid: "b-1" } } });
    expect(screen.queryByRole("button", { name: "Вернуть" })).toBeNull();
  });

  it("names the rows that could not be put back", async () => {
    mocks.undoPantry.mockResolvedValueOnce({ already_undone: false, undone: 1, skipped: ["Бананы"] });
    show(<PantryUpdate {...props("food_pantry_update", data)} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Возвращено не всё" })).toBeTruthy());
    expect(screen.getByText("Уже меняли после этого: Бананы")).toBeTruthy();
  });

  it("keeps the button after a failure", async () => {
    mocks.undoPantry.mockRejectedValueOnce(new Error("offline"));
    show(<PantryUpdate {...props("food_pantry_update", data)} />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Не получилось вернуть"));
    expect(screen.getByRole("button", { name: "Вернуть" })).toBeTruthy();
  });

  it("offers no undo when nothing changed", () => {
    const { container } = show(
      <PantryUpdate {...props("food_pantry_update", { batch_id: "", unchanged: 3, added: [], changed: [], removed: [] })} />,
    );
    expect(screen.getByRole("region", { name: "«Дома» без изменений" })).toBeTruthy();
    expect(footer(container)).toBeNull();
  });
});
