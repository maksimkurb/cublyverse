import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi, type Mock } from "vitest";

import type { HealthDiary, HealthPoint, HealthReading, HealthSeries } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { makeDiary, makeReading } from "../../test/healthFixtures";
import { renderWithHost } from "../../test/render";
import { ToastHost } from "../../ui/toasts";
import * as data from "./data";
import HealthScreen from "./HealthScreen";
import { selectDiary } from "./selection";

vi.mock("./data", () =>
  Object.fromEntries(
    [
      "useHealthDiaries",
      "useHealthReadings",
      "useHealthSeries",
      "useHealthSummary",
      "useHealthProfile",
      "useHealthNorms",
      "useHealthViewers",
      "useHealthPeople",
      "useHealthMutations",
    ].map((name) => [name, vi.fn()]),
  ),
);

const ok = (value: unknown) => ({ data: value, isSuccess: true, isPending: false, isError: false, refetch: vi.fn() });
const set = (name: keyof typeof data, value: unknown) => (data[name] as unknown as Mock).mockReturnValue(value);

const names = ["create", "update", "remove", "saveProfile", "share", "leave", "send"] as const;
let mutations: Record<(typeof names)[number], Mock>;

const anna = makeDiary({ owner_id: "anna", display_name: "Анна", mine: false });

function point(at: string, systolic: number): HealthPoint {
  const stat = (value: number) => ({ avg: value, min: value, max: value, count: 6, above: 0 });
  return { at, count: 6, above: 2, values: { systolic: stat(systolic), diastolic: stat(85) } };
}

const series = (points: HealthPoint[]): HealthSeries => ({
  metric: "pressure",
  bucket: "month",
  points,
  thresholds: [{ line: "systolic", value: 135, label: "Верхнее" }],
  zones: [
    { line: "systolic", from: 140, zone: "yellow" },
    { line: "systolic", from: 160, zone: "red" },
  ],
  assessed: true,
  first_at: points[0]?.at,
});

function show(path: string, { diaries = [makeDiary()], readings = [] as HealthReading[], host = makeFakeHost() }: { diaries?: HealthDiary[]; readings?: HealthReading[]; host?: ReturnType<typeof makeFakeHost> } = {}) {
  window.history.replaceState(null, "", `/app/health${path}`);
  set("useHealthDiaries", ok(diaries));
  set("useHealthReadings", { ...ok({ pages: [{ items: readings }] }), hasNextPage: false });
  renderWithHost(
    <>
      <HealthScreen />
      <ToastHost />
    </>,
    host,
  );
  return host;
}

const enter = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

beforeEach(() => {
  const stored = new Map<string, string>();
  vi.stubGlobal("localStorage", { getItem: (key: string) => stored.get(key) ?? null, setItem: (key: string, value: string) => stored.set(key, value) });
  act(() => selectDiary(null));
  mutations = Object.fromEntries(names.map((name) => [name, vi.fn().mockResolvedValue(undefined)])) as typeof mutations;
  set("useHealthMutations", Object.fromEntries(names.map((name) => [name, { mutateAsync: mutations[name], isPending: false }])));
  (data.useHealthSeries as Mock).mockImplementation((_owner, _metric, _bucket, chunks: unknown[]) =>
    chunks.map(() => ok(series([point("2026-10-01T00:00:00+03:00", 140), point("2026-11-01T00:00:00+03:00", 137)]))),
  );
  set(
    "useHealthSummary",
    ok({
      metric: "pressure",
      count: 12,
      lines: [
        { line: "systolic", count: 12, average: 134, median: 133, min: 112, max: 171 },
        { line: "diastolic", count: 12, average: 84, median: 84, min: 70, max: 98 },
      ],
      counters: [{ label: "140/90 и выше", count: 3 }],
      histogram: [
        { label: "130–139", count: 7, zone: "green" },
        { label: "140–149", count: 2, zone: "yellow" },
        { label: "160 и выше", count: 1, zone: "red" },
      ],
      day_parts: [{ label: "Утро, до 12", count: 8, averages: { systolic: 138, diastolic: 86 } }],
    }),
  );
  set("useHealthProfile", ok({ birth_date: "1960-05-01", age: 66, height_cm: 172, high_risk: false, assessed: true, goal: { systolic: 140, diastolic: 90 }, weight_kg: 78.4 }));
  set("useHealthViewers", ok([]));
  set("useHealthPeople", ok([{ user_id: "anna", display_name: "Анна", email: "anna@example.com", avatar_url: "" }]));
  set("useHealthNorms", ok([]));
});

describe("«Сегодня»", () => {
  it("goes through the fields by itself, saves and explains the reading", async () => {
    mutations.create.mockResolvedValue(makeReading({ id: "new" }));
    show("");
    enter("Верхнее", "146");
    expect(screen.getByLabelText("Нижнее")).toHaveFocus();
    enter("Нижнее", "88");
    expect(screen.getByLabelText("Пульс")).toHaveFocus();
    press("Сохранить");
    expect(await screen.findByText("146/88: повышено")).toBeInTheDocument();
    expect(mutations.create).toHaveBeenCalledWith({ body: { kind: "pressure", systolic: 146, diastolic: 88, note: "", client_id: expect.any(String) } });
    expect(screen.getByLabelText("Верхнее")).toHaveValue("");

    press("Отменить");
    await waitFor(() => expect(mutations.remove).toHaveBeenCalledWith({ params: { path: { id: "new" } } }));
  });

  it("keeps the values of a failed request and repeats it as the same reading", async () => {
    mutations.create.mockRejectedValue(new TypeError("offline"));
    show("");
    press("Сахар");
    enter("Сахар, ммоль/л", "5,6");
    press("Сохранить");
    expect(screen.getByRole("alert")).toHaveTextContent("Выберите, когда измеряли");
    press("Натощак");
    press("Сохранить");
    await waitFor(() => expect(screen.getByRole("alert")).not.toHaveTextContent("Выберите"));
    expect(screen.getByLabelText("Сахар, ммоль/л")).toHaveValue("5,6");
    press("Сохранить");
    await waitFor(() => expect(mutations.create).toHaveBeenCalledTimes(2));
    expect(mutations.create.mock.calls[1]).toEqual(mutations.create.mock.calls[0]);
    expect(localStorage.getItem("health.kind")).toBe("glucose");
  });

  it("corrects a reading and brings a deleted one back", async () => {
    show("", { readings: [makeReading()] });
    press("Действия с замером 146/88, 08:00");
    fireEvent.click(screen.getByRole("menuitem", { name: "Изменить" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.change(dialog.getByLabelText("Верхнее"), { target: { value: "136" } });
    fireEvent.click(dialog.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(mutations.update).toHaveBeenCalledWith({ params: { path: { id: "reading-1" } }, body: expect.objectContaining({ systolic: 136, pulse: 72 }) }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    press("Действия с замером 146/88, 08:00");
    fireEvent.click(screen.getByRole("menuitem", { name: "Удалить" }));
    fireEvent.click(await screen.findByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(mutations.create).toHaveBeenCalledWith({ body: expect.objectContaining({ systolic: 146, measured_at: "2026-12-27T08:00:00+03:00" }) }));
  });
});

describe("a diary of another person", () => {
  it("opens from the bot's link and cannot be changed", () => {
    show("?tab=history&diary=anna", { diaries: [makeDiary(), anna], readings: [makeReading()] });
    expect(screen.getByText("Только просмотр")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Анна. Переключить дневник" })).toBeInTheDocument();
    expect(window.location.search).toBe("?tab=history");
    expect(screen.queryByRole("button", { name: /Действия с замером/ })).not.toBeInTheDocument();
  });

  it("sends the file of a shared diary to the reader", async () => {
    show("?tab=history&diary=anna", { diaries: [makeDiary(), anna], readings: [makeReading()] });
    fireEvent.click(screen.getByRole("button", { name: /^Скачать отчёт/ }));
    expect(screen.getByText(/Дневник: Анна/)).toBeInTheDocument();
    press("Прислать в чат");
    await waitFor(() => expect(mutations.send).toHaveBeenCalledWith({ body: expect.objectContaining({ format: "pdf", owner_id: "anna" }) }));
  });

  it("shows an empty number as a zero", () => {
    show("");
    expect(screen.getByLabelText("Верхнее")).toHaveAttribute("placeholder", "0");
    expect(screen.getByLabelText("Верхнее")).toHaveValue("");
  });

  it("has no entry, and the access can be given up", async () => {
    const host = makeFakeHost();
    vi.spyOn(host, "showConfirm").mockResolvedValue(true);
    show("?diary=anna", { diaries: [makeDiary(), anna], host });
    expect(screen.queryByLabelText("Верхнее")).not.toBeInTheDocument();
    press("Обо мне");
    press("Отказаться от доступа");
    await waitFor(() => expect(mutations.leave).toHaveBeenCalledWith({ params: { path: { owner_id: "anna" } } }));
  });
});

describe("«История»", () => {
  it("shows the averages, the time of day, the distribution and the months", () => {
    show("?tab=history");
    expect(screen.getByRole("heading", { name: "В среднем 134/84" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "По времени суток" })).toHaveTextContent("Утро, до 128 замеров138/86");
    expect(screen.getByRole("region", { name: "Распределение верхнего давления" })).toHaveTextContent("130–1397ниже порога140–1492повышенное160 и выше1высокое");
    press("Как читать распределение");
    expect(screen.getByText(/Полоса показывает/)).toBeInTheDocument();
    const months = screen.getByRole("region", { name: "По месяцам" });
    expect(within(months).getAllByRole("listitem")[0]).toHaveTextContent("Ноябрь 20266 замеров, выше нормы 2137/85−3/0");
  });

  it("asks only for the pieces in sight and moves by the keys", async () => {
    show("?tab=history");
    const requests = (data.useHealthSeries as Mock).mock.calls.filter(([, , bucket]) => bucket === "raw");
    expect(requests[0][3].length).toBeLessThanOrEqual(3);
    const chart = screen.getByRole("group", { name: /^График/ });
    const before = chart.getAttribute("aria-label");
    fireEvent.keyDown(chart, { key: "ArrowLeft" });
    await waitFor(() => expect(chart.getAttribute("aria-label")).not.toBe(before));
    fireEvent.click(await screen.findByRole("button", { name: "К сегодня" }));
    await waitFor(() => expect(chart.getAttribute("aria-label")).toBe(before));
  });

  it("leads the cursor under a held finger and scrolls under a quick one", () => {
    vi.useFakeTimers({ now: new Date("2026-12-27T12:00:00+03:00") });
    try {
      const reading = (day: string, systolic: number): HealthPoint => ({
        ...point(`2026-12-${day}T08:00:00+03:00`, systolic),
        reading: makeReading({ id: day, systolic, diastolic: 85, measured_at: `2026-12-${day}T08:00:00+03:00` }),
      });
      (data.useHealthSeries as Mock).mockImplementation((_owner, _metric, _bucket, chunks: unknown[]) =>
        chunks.map((_, index) => ok(series(index === 0 ? [reading("05", 131), reading("20", 164)] : []))),
      );
      show("?tab=history");
      const chart = screen.getByRole("group", { name: /^График/ });
      const plot = chart.querySelector("svg") as SVGSVGElement;
      const touch = { pointerId: 1, pointerType: "touch" };
      const range = chart.getAttribute("aria-label");
      expect(plot.querySelectorAll("circle.health-zone--red")).toHaveLength(1);

      fireEvent.pointerDown(plot, { ...touch, clientX: 60 });
      act(() => void vi.advanceTimersByTime(300));
      expect(screen.getByText("131/85", { selector: "b" })).toBeInTheDocument();
      fireEvent.pointerMove(plot, { ...touch, clientX: 280 });
      expect(screen.getByText("164/85", { selector: "b" })).toBeInTheDocument();
      fireEvent.pointerUp(plot, { ...touch, clientX: 280 });
      act(() => void vi.advanceTimersByTime(300));
      expect(screen.getByText("164/85", { selector: "b" })).toBeInTheDocument();
      expect(chart.getAttribute("aria-label")).toBe(range);

      fireEvent.pointerDown(plot, { ...touch, clientX: 60 });
      fireEvent.pointerMove(plot, { ...touch, clientX: 120 });
      act(() => void vi.advanceTimersByTime(300));
      expect(screen.queryByText("164/85", { selector: "b" })).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([["Excel", "xlsx"], ["JSON", "json"]])("sends the period on the chart as %s", async (label, format) => {
    show("?tab=history");
    fireEvent.click(screen.getByRole("button", { name: /^Скачать отчёт/ }));
    press(label);
    press("Прислать в чат");
    await waitFor(() => expect(mutations.send).toHaveBeenCalledWith({ body: expect.objectContaining({ format, timezone: "Europe/Moscow" }) }));
  });

  it("invites to the first reading when there is nothing to show", () => {
    (data.useHealthSeries as Mock).mockReturnValue([ok(series([]))]);
    show("?tab=history");
    press("Записать замер");
    expect(screen.getByLabelText("Верхнее")).toBeInTheDocument();
  });
});

describe("«Обо мне»", () => {
  it("stores the person and writes a new weight as a reading", async () => {
    show("?tab=about");
    enter("Вес, кг", "77,9");
    fireEvent.click(screen.getByRole("switch"));
    press("Сохранить");
    await waitFor(() => expect(mutations.create).toHaveBeenCalledWith({ body: { kind: "weight", weight_kg: 77.9, client_id: expect.any(String) } }));
    expect(mutations.saveProfile).toHaveBeenCalledWith({ body: { birth_date: "1960-05-01", height_cm: 172, high_risk: true } });
  });

  it("opens the diary to a person", async () => {
    show("?tab=about");
    fireEvent.click(screen.getByRole("button", { name: /^Кто видит мой дневник/ }));
    fireEvent.click(await screen.findByRole("checkbox", { name: "Анна" }));
    press("Открыть доступ · 1");
    await waitFor(() => expect(mutations.share).toHaveBeenCalledWith({ body: { user_ids: ["anna"] } }));
  });
});
