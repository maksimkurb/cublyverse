import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi, type Mock } from "vitest";

import type { TodoList } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { makeTodoList } from "../../test/fixtures";
import { renderWithHost } from "../../test/render";
import { resetToastsForTests, ToastHost } from "../../ui/toasts";
import { TodoPanel } from "./TodoPanel";
import * as data from "./todoData";

vi.mock("./todoData", () => {
  const names = [
    "useTodoLists", "useTodoPeople", "useCreateTodoList", "useRenameTodoList", "useDeleteTodoList", "useLeaveTodoList",
    "useShareTodoList", "useAddTodoItem", "useUpdateTodoItem", "useDeleteTodoItem", "useClearDoneTodoItems",
  ];
  return Object.fromEntries(names.map((name) => [name, vi.fn()]));
});

type Mutations = Exclude<keyof typeof data, "useTodoLists" | "useTodoPeople" | "todoQueryKey">;

function mutation(name: Mutations, result: unknown = undefined) {
  const mutateAsync = vi.fn().mockResolvedValue(result);
  (data[name] as unknown as Mock).mockReturnValue({ mutateAsync, isPending: false });
  return mutateAsync;
}

const anna = { user_id: "anna", display_name: "Анна", avatar_url: "", email: "anna@example.com" };
const boris = { user_id: "boris", display_name: "Борис", avatar_url: "", email: "boris@example.com" };
const me = { user_id: "me", display_name: "Я", avatar_url: "" };

function show(lists: TodoList[], open?: string, host = makeFakeHost()) {
  window.history.replaceState(null, "", `/app/reminders?tab=lists${open ? `&list=${open}` : ""}`);
  vi.mocked(data.useTodoLists).mockReturnValue({ data: lists, isSuccess: true, isPending: false, isError: false } as never);
  renderWithHost(<TodoPanel tabs={null} currentUserId="me" />, host);
  return host;
}

beforeEach(() => {
  resetToastsForTests();
  for (const name of ["useCreateTodoList", "useRenameTodoList", "useDeleteTodoList", "useLeaveTodoList", "useShareTodoList", "useAddTodoItem", "useUpdateTodoItem", "useDeleteTodoItem", "useClearDoneTodoItems"] as const) {
    mutation(name);
  }
  vi.mocked(data.useTodoPeople).mockReturnValue({ data: [anna, boris], isSuccess: true, isPending: false, isError: false } as never);
});

const list = makeTodoList({
  id: "dacha",
  members: [me, anna],
  items: [
    { id: "paint", text: "Купить краску", done: false },
    { id: "fence", text: "Покрасить забор", done: true, done_by: "anna" },
  ],
});

describe("TodoPanel", () => {
  it("creates a list and opens it", async () => {
    const create = mutation("useCreateTodoList", makeTodoList({ id: "new" }));
    show([]);
    const input = screen.getByLabelText("Название нового списка");
    fireEvent.click(screen.getByRole("button", { name: "Новый список" }));
    expect(input).toHaveFocus();
    fireEvent.change(input, { target: { value: " Отпуск " } });
    fireEvent.click(screen.getByRole("button", { name: "Создать список" }));
    await waitFor(() => expect(window.location.search).toBe("?tab=lists&list=new"));
    expect(create).toHaveBeenCalledWith({ body: { title: "Отпуск" } });
  });

  it("opens a list from the overview", () => {
    show([list]);
    fireEvent.click(screen.getByRole("button", { name: /^Дача/ }));
    expect(screen.getByRole("list", { name: "Дела" })).toHaveTextContent("Купить краску");
    expect(screen.getByRole("list", { name: "Сделано" })).toHaveTextContent("отметка: Анна");
  });

  it("adds and marks items", async () => {
    const add = mutation("useAddTodoItem");
    const update = mutation("useUpdateTodoItem");
    show([list], "dacha");
    const input = screen.getByLabelText("Новое дело");
    fireEvent.change(input, { target: { value: "Полить огурцы" } });
    fireEvent.submit(input);
    await waitFor(() => expect(input).toHaveValue(""));
    expect(add).toHaveBeenCalledWith({ params: { path: { id: "dacha" } }, body: { text: "Полить огурцы" } });

    fireEvent.click(screen.getByRole("checkbox", { name: "Сделано: Купить краску" }));
    expect(update).toHaveBeenCalledWith({ params: { path: { id: "dacha", item_id: "paint" } }, body: { done: true } });
  });

  it("keeps the text when adding fails", async () => {
    vi.mocked(data.useAddTodoItem).mockReturnValue({ mutateAsync: vi.fn().mockRejectedValue(new Error("x")), isPending: false } as never);
    const host = makeFakeHost();
    const alert = vi.spyOn(host, "showAlert");
    show([list], "dacha", host);
    const input = screen.getByLabelText("Новое дело");
    fireEvent.change(input, { target: { value: "Полить огурцы" } });
    fireEvent.submit(input);
    await waitFor(() => expect(alert).toHaveBeenCalled());
    expect(input).toHaveValue("Полить огурцы");
  });

  it("shares with the chosen people and names those the bot missed", async () => {
    const share = mutation("useShareTodoList", { list, notified: 0, unreached: ["Борис"] });
    const host = makeFakeHost();
    const alert = vi.spyOn(host, "showAlert");
    show([list], "dacha", host);
    fireEvent.click(screen.getByRole("button", { name: "Кому открыт доступ" }));
    const people = within(await screen.findByRole("list", { name: "Люди" }));
    expect(people.getByRole("checkbox", { name: "Анна" })).toBeChecked();
    fireEvent.click(people.getByText("Борис"));
    fireEvent.click(screen.getByRole("button", { name: "Открыть доступ · 2" }));
    await waitFor(() => expect(alert).toHaveBeenCalledWith(expect.stringContaining("Борис")));
    expect(share).toHaveBeenCalledWith({ params: { path: { id: "dacha" } }, body: { user_ids: ["anna", "boris"] } });
  });

  it("deletes an item at once and brings it back with its mark", async () => {
    const remove = mutation("useDeleteTodoItem");
    const add = mutation("useAddTodoItem", { ...list, items: [{ id: "again", text: "Покрасить забор", done: false }] });
    const update = mutation("useUpdateTodoItem");
    renderWithHost(<ToastHost />);
    show([list], "dacha");
    fireEvent.click(screen.getByRole("button", { name: "Действия: Покрасить забор" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Удалить" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith({ params: { path: { id: "dacha", item_id: "fence" } } }));
    expect(await screen.findByText("Удалено: Покрасить забор")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith({ params: { path: { id: "dacha", item_id: "again" } }, body: { done: true } }),
    );
    expect(add).toHaveBeenCalledWith({ params: { path: { id: "dacha" } }, body: { text: "Покрасить забор" } });
  });

  it("lets a guest leave but not share or delete", async () => {
    const leave = mutation("useLeaveTodoList");
    show([{ ...list, is_owner: false }], "dacha");
    expect(screen.queryByRole("button", { name: "Кому открыт доступ" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Действия со списком" }));
    expect(screen.queryByRole("menuitem", { name: "Удалить список" })).toBeNull();
    fireEvent.click(screen.getByRole("menuitem", { name: "Выйти из списка" }));
    await waitFor(() => expect(leave).toHaveBeenCalled());
    await waitFor(() => expect(window.location.search).toBe("?tab=lists"));
  });

  it("explains a link to a list without access", () => {
    show([], "gone");
    expect(screen.getByText(/Этого списка больше нет/)).toBeInTheDocument();
  });
});
