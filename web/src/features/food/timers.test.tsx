import { act, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ActiveTimers } from "./timers";

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", () => ({ kubiReact: react }));

const list = vi.hoisted(() => ({ data: undefined as unknown, dataUpdatedAt: 0 }));
vi.mock("./data", () => ({
  useFoodTimers: () => list,
  useCancelFoodTimer: () => ({ mutateAsync: vi.fn() }),
}));

const NOW = new Date("2026-12-14T18:00:00Z");
const timer = (id: string, seconds: number) => ({ id, label: "Суп", ends_at: new Date(NOW.getTime() + seconds * 1000).toISOString(), rung: seconds <= 0 });

beforeEach(() => {
  vi.useFakeTimers({ now: NOW });
  react.mockReset();
  list.dataUpdatedAt = NOW.getTime();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("ActiveTimers: a rung timer", () => {
  it("stays until dismissed and says how long ago it rang", () => {
    list.data = { server_time: NOW.toISOString(), timers: [timer("late", -3600)] };
    const { getByRole, getByText } = render(<ActiveTimers workspaceId="s" />);
    getByText("Звонил 1 час назад");
    getByRole("button", { name: "Отключить таймер: Суп" });
  });

  it("is «Готов!» right after the ring", () => {
    list.data = { server_time: NOW.toISOString(), timers: [timer("now", -5)] };
    render(<ActiveTimers workspaceId="s" />).getByText("Готов!");
  });
});

describe("ActiveTimers: Kubi", () => {
  it("is alarmed when a running timer rings, not by one already done", () => {
    list.data = { server_time: NOW.toISOString(), timers: [timer("done", -5), timer("running", 2)] };
    render(<ActiveTimers workspaceId="s" />);
    expect(react).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(5000));
    expect(react).toHaveBeenCalledTimes(1);
    expect(react).toHaveBeenCalledWith("alarm");
  });
});
