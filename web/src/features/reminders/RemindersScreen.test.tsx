import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Me } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { makeReminder } from "../../test/fixtures";
import { renderWithHost } from "../../test/render";
import RemindersScreen from "./RemindersScreen";
import { useCompleteReminder, useCreateReminder, useRemindersQuery, useSetReminderEnabled } from "./data";

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useRemindersQuery: vi.fn(),
    useSetReminderEnabled: vi.fn(),
    useCompleteReminder: vi.fn(),
    useCreateReminder: vi.fn(),
  };
});

vi.mock("../workspaces/selection", () => ({
  useCurrentWorkspace: () => ({ current: { id: "44444444-4444-4444-8444-444444444444", name: "Личное" } }),
}));
vi.mock("../workspaces/SpaceBar", () => ({ SpaceButton: () => null, SpaceState: () => null }));
vi.mock("../workspaces/data", () => ({ useWorkspaceMembers: () => ({ data: [] }) }));

const user: Me = {
  id: "user-1",
  email: null,
  display_name: null,
  delivery_mode: "telegram_then_matrix",
  disabled_modules: [],
  mascot: "cat",
  created_at: "2026-01-15T09:30:00Z",
  bindings: [],
};

vi.mock("../../auth/AuthProvider", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../auth/AuthProvider")>();
  return {
    ...actual,
    useAuth: () => ({
      user,
      host: makeFakeHost(),
      updateUser: vi.fn(),
      signOut: vi.fn(),
    }),
  };
});

const queryMock = vi.mocked(useRemindersQuery);
const updateMock = vi.mocked(useSetReminderEnabled);
const completeMock = vi.mocked(useCompleteReminder);
const createReminder = vi.fn();

function queryResult(overrides: Record<string, unknown>) {
  return {
    data: undefined,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  } as unknown as ReturnType<typeof useRemindersQuery>;
}

/** The list below the hero, which repeats the next reminder by design. */
const list = () => within(screen.getByRole("region", { name: "Напоминания" }));

function renderScreen(host = makeFakeHost()) {
  renderWithHost(<RemindersScreen />, host);
  return host;
}

beforeEach(() => {
  react.mockReset();
  queryMock.mockReset();
  updateMock.mockReset();
  completeMock.mockReset();
  createReminder.mockReset().mockResolvedValue(undefined);
  vi.mocked(useCreateReminder).mockReturnValue({ mutateAsync: createReminder, isPending: false } as never);
  completeMock.mockReturnValue({
    mutateAsync: vi.fn().mockResolvedValue(undefined),
  } as unknown as ReturnType<typeof useCompleteReminder>);
  updateMock.mockReturnValue({
    mutateAsync: vi.fn().mockResolvedValue(undefined),
  } as unknown as ReturnType<typeof useSetReminderEnabled>);
});

describe("RemindersScreen: archive", () => {
  const past = makeReminder({
    id: "past",
    message: "Записаться к врачу",
    schedule_kind: "once",
    schedule_days: [],
    start_date: "2020-01-05",
    enabled: false,
    next_due_at: null,
  });

  beforeEach(() => window.history.replaceState(null, "", "/app/reminders"));

  it("keeps past reminders out of the list and opens them from the link below", () => {
    queryMock.mockReturnValue(queryResult({ data: [makeReminder(), past] }));
    renderScreen();
    expect(screen.queryByText("Записаться к врачу")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Архив · 1" }));
    const archive = within(screen.getByRole("region", { name: "Архив" }));
    expect(archive.getByText("Записаться к врачу")).toBeInTheDocument();
    expect(archive.queryByRole("switch")).toBeNull();
    expect(screen.queryByRole("region", { name: "Напоминания" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "К списку напоминаний" }));
    expect(screen.getByRole("region", { name: "Напоминания" })).toBeInTheDocument();
  });

  it("offers to switch a past reminder on again when it is edited", async () => {
    window.history.replaceState(null, "", "/app/reminders?view=archive");
    queryMock.mockReturnValue(queryResult({ data: [past] }));
    renderWithHost(
      <QueryClientProvider client={new QueryClient()}>
        <RemindersScreen />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Изменить напоминание: Записаться к врачу" }));
    expect(await screen.findByRole("switch", { name: "Включено" })).toBeChecked();
  });

  it("keeps the tabs in the archive and leaves it through them", () => {
    window.history.replaceState(null, "", "/app/reminders?view=archive");
    queryMock.mockReturnValue(queryResult({ data: [makeReminder(), past] }));
    renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Напоминания", pressed: true }));
    expect(screen.queryByRole("region", { name: "Архив" })).toBeNull();
    expect(screen.getByRole("region", { name: "Напоминания" })).toBeInTheDocument();
  });

  it("has no link when nothing is archived", () => {
    queryMock.mockReturnValue(queryResult({ data: [makeReminder()] }));
    renderScreen();
    expect(screen.queryByRole("button", { name: /^Архив/ })).toBeNull();
  });
});

describe("RemindersScreen: typed line", () => {
  beforeEach(() => window.history.replaceState(null, "", "/app/reminders"));

  function type(value: string) {
    queryMock.mockReturnValue(queryResult({ data: [] }));
    renderWithHost(
      <QueryClientProvider client={new QueryClient()}>
        <RemindersScreen />
      </QueryClientProvider>,
    );
    const input = screen.getByLabelText("О чём напомнить");
    fireEvent.change(input, { target: { value } });
    return input;
  }

  it("adds a one-time reminder without the assistant", async () => {
    const input = type("позвонить маме завтра в 9");
    expect(screen.getByRole("button", { name: "Завтра в 09:00" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.submit(input);
    await waitFor(() => expect(input).toHaveValue(""));
    expect(createReminder.mock.calls[0][0].body).toMatchObject({
      message: "Позвонить маме",
      schedule_kind: "once",
      time: "09:00",
      space_id: "44444444-4444-4444-8444-444444444444",
    });
    expect(window.location.search).toBe("");
  });

  it("takes the picked moment when the line names none", async () => {
    const input = type("Купить молоко");
    fireEvent.click(screen.getByRole("button", { name: "Завтра в 9:00" }));
    fireEvent.submit(input);
    await waitFor(() => expect(createReminder).toHaveBeenCalled());
    expect(createReminder.mock.calls[0][0].body).toMatchObject({ message: "Купить молоко", time: "09:00" });
  });

  it("keeps the line when saving fails", async () => {
    createReminder.mockRejectedValue(new Error("x"));
    const input = type("Купить молоко");
    fireEvent.submit(input);
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(input).toHaveValue("Купить молоко");
  });

  it("opens the form with the text for a repeating reminder", async () => {
    fireEvent.submit(type("каждый день в 9 пить таблетку"));
    expect(await screen.findByLabelText("Что напомнить")).toHaveValue("каждый день в 9 пить таблетку");
    expect(createReminder).not.toHaveBeenCalled();
  });
});

describe("RemindersScreen", () => {
  it("shows reminders as alarm clock rows", () => {
    queryMock.mockReturnValue(queryResult({ data: [makeReminder()] }));
    renderScreen();

    expect(list().getAllByText("09:30")[0]).toBeInTheDocument();
    expect(list().getByText("Выпить таблетку")).toBeInTheDocument();
    expect(screen.getByText("каждую неделю по пн, ср, пт в 09:30 · повтор каждые 10 мин")).toBeInTheDocument();
    expect(screen.getByText("Следующее: 12.01 09:30")).toBeInTheDocument();
    expect(screen.getByRole("switch")).toBeChecked();
    expect(screen.getByRole("button", { name: "Новое напоминание" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Голосовой ассистент Куби" })).toBeInTheDocument();
  });

  it("confirms a pending occurrence with the Выполнено button", async () => {    queryMock.mockReturnValue(
      queryResult({
        data: [
          makeReminder({
            active_occurrence: {
              id: "33333333-3333-4333-8333-333333333333",
              reminder_id: "11111111-1111-4111-8111-111111111111",
              scheduled_at: "2026-01-12T06:30:00Z",
              first_sent_at: "2026-01-12T06:30:00Z",
              repeat_count: 1,
              next_repeat_at: null,
              status: "active",
              completed_at: null,
            },
          }),
        ],
      }),
    );
    const mutateAsync = vi.fn().mockResolvedValue(undefined);
    completeMock.mockReturnValue({ mutateAsync } as unknown as ReturnType<typeof useCompleteReminder>);
    renderScreen();

    expect(screen.getByText(/^Ждёт отметки с/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Выполнено" }));

    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "11111111-1111-4111-8111-111111111111" } },
      }),
    );
  });

  it("filters the list by one-time reminders", () => {
    queryMock.mockReturnValue(
      queryResult({
        data: [
          makeReminder(),
          makeReminder({
            id: "44444444-4444-4444-8444-444444444444",
            message: "Записаться к врачу",
            schedule_kind: "once",
            schedule_days: [],
            start_date: "2027-03-20",
          }),
        ],
      }),
    );
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Один раз" }));

    expect(list().queryByText("Выпить таблетку")).not.toBeInTheDocument();
    expect(list().getByText("Записаться к врачу")).toBeInTheDocument();
  });

  it("shows the empty state", () => {
    queryMock.mockReturnValue(queryResult({ data: [] }));
    renderScreen();

    expect(screen.getByText("Нет напоминаний")).toBeInTheDocument();
    expect(
      screen.getByText("Добавьте первое напоминание — оно появится здесь как будильник"),
    ).toBeInTheDocument();
  });

  it("shows the load error and a retry button", () => {
    const refetch = vi.fn();
    queryMock.mockReturnValue(
      queryResult({ isError: true, isSuccess: false, error: { code: "internal", message: "Сервер упал" }, refetch }),
    );
    renderScreen();

    expect(screen.getByRole("alert")).toHaveTextContent("Сервер упал");
    fireEvent.click(screen.getByRole("button", { name: "Повторить" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("rolls the switch back and shows an alert when the update fails", async () => {
    queryMock.mockReturnValue(queryResult({ data: [makeReminder({ enabled: true })] }));
    const mutateAsync = vi.fn().mockRejectedValue({ code: "internal", message: "Сервер упал" });
    updateMock.mockReturnValue({ mutateAsync } as unknown as ReturnType<typeof useSetReminderEnabled>);
    const host = renderScreen();

    const control = screen.getByRole("switch");
    expect(control).toBeChecked();
    fireEvent.click(control);

    // Optimistic: the switch flips before the request settles.
    expect(control).not.toBeChecked();

    await waitFor(() =>
      expect(host.showAlert).toHaveBeenCalledWith("Не удалось изменить напоминание: Сервер упал"),
    );
    expect(control).toBeChecked();
    expect(mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({ body: { enabled: false } }),
    );
  });

  it("keeps the new state after a successful toggle", async () => {
    queryMock.mockReturnValue(queryResult({ data: [makeReminder({ enabled: true })] }));
    const host = renderScreen();

    fireEvent.click(screen.getByRole("switch"));

    await waitFor(() => expect(screen.getByRole("switch")).not.toBeChecked());
    expect(host.showAlert).not.toHaveBeenCalled();
  });

  it("shows one pending hero and leaves the list to the remaining reminders", () => {
    const occurrence = {
      id: "33333333-3333-4333-8333-333333333333",
      reminder_id: "11111111-1111-4111-8111-111111111111",
      scheduled_at: "2026-01-12T06:30:00Z",
      first_sent_at: "2026-01-12T06:30:00Z",
      repeat_count: 1,
      next_repeat_at: null,
      status: "active" as const,
      completed_at: null,
    };
    queryMock.mockReturnValue(
      queryResult({
        data: [
          makeReminder({ message: "Выпить таблетку", active_occurrence: occurrence }),
          makeReminder({
            id: "44444444-4444-4444-8444-444444444444",
            message: "Позвонить маме",
            active_occurrence: { ...occurrence, id: "55555555-5555-4555-8555-555555555555" },
          }),
          makeReminder({ id: "66666666-6666-4666-8666-666666666666", message: "Полить цветы" }),
        ],
      }),
    );
    renderScreen();

    // One hero only, and it is the first pending reminder.
    expect(screen.getAllByText(/^Ждёт отметки с/)).toHaveLength(1);
    // The hero is not repeated in the list; the other pending reminder stays there.
    // The sticky strip repeats the title for the scrolled state only.
    expect(screen.getAllByText("Выпить таблетку", { ignore: ".kb-strip__short" })).toHaveLength(1);
    expect(screen.getByText("Позвонить маме")).toBeInTheDocument();
    // Every other pending row can be confirmed by itself.
    expect(screen.getByRole("button", { name: "Выполнено: Позвонить маме" })).toBeInTheDocument();
    // The mark takes the place of the switch; it is switched off in the editor.
    expect(screen.queryByRole("switch", { name: "Включить напоминание: Позвонить маме" })).toBeNull();
    expect(screen.getByRole("switch", { name: "Включить напоминание: Полить цветы" })).toBeInTheDocument();
    expect(screen.getByText("Полить цветы")).toBeInTheDocument();
  });
});

describe("RemindersScreen: Kubi", () => {
  const pending = makeReminder({
    active_occurrence: {
      id: "33333333-3333-4333-8333-333333333333",
      reminder_id: "11111111-1111-4111-8111-111111111111",
      scheduled_at: "2026-01-12T06:30:00Z",
      first_sent_at: "2026-01-12T06:30:00Z",
      repeat_count: 1,
      next_repeat_at: null,
      status: "active",
      completed_at: null,
    },
  });

  it("jumps after a reminder is marked done, not on rendering it", async () => {
    queryMock.mockReturnValue(queryResult({ data: [pending] }));
    renderScreen();
    expect(react).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Выполнено" }));
    await waitFor(() => expect(react).toHaveBeenCalledWith("jump"));
    expect(react).toHaveBeenCalledTimes(1);
  });

  it("shakes its head when marking fails", async () => {
    queryMock.mockReturnValue(queryResult({ data: [pending] }));
    completeMock.mockReturnValue({
      mutateAsync: vi.fn().mockRejectedValue(new Error("boom")),
    } as unknown as ReturnType<typeof useCompleteReminder>);
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Выполнено" }));
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).not.toHaveBeenCalledWith("jump");
  });
});
