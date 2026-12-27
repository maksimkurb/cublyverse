// The crash screen: the inline script of `index.html` runs as it is, the React
// boundary reports into it.

import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { CrashBoundary } from "./CrashBoundary";

const html = readFileSync(resolve(process.cwd(), "index.html"), "utf8");
const boot = /<script>([\s\S]*?)<\/script>/.exec(html)?.[1] ?? "";

const session = new Map<string, string>();
let listeners: Array<[string, EventListenerOrEventListenerObject, unknown]> = [];
let reload: ReturnType<typeof vi.fn>;

/** Runs the inline script with a page address and remembers its listeners. */
function start({ worker = false, href = "https://verse.test/app/food" } = {}) {
  const unregister = vi.fn().mockResolvedValue(true);
  reload = vi.fn();
  vi.stubGlobal("navigator", {
    onLine: true,
    userAgent: "TestBrowser/1.0",
    clipboard: { writeText: vi.fn().mockResolvedValue(undefined) },
    serviceWorker: { controller: worker ? {} : null, getRegistrations: async () => [{ unregister }] },
  });
  vi.stubGlobal("sessionStorage", {
    getItem: (key: string) => session.get(key) ?? null,
    setItem: (key: string, value: string) => session.set(key, value),
    removeItem: (key: string) => session.delete(key),
  });
  const url = new URL(href);
  new Function("location", boot)({ origin: url.origin, pathname: url.pathname, hash: url.hash, reload });
  return { unregister };
}

function failScript() {
  const script = document.createElement("script");
  script.type = "module";
  Object.defineProperty(script, "src", { value: "https://verse.test/app/assets/index-new.js" });
  document.body.appendChild(script);
  script.dispatchEvent(new Event("error"));
}

const reportText = () => screen.getByLabelText<HTMLTextAreaElement>("Отчёт об ошибке").value;

function Broken(): never {
  throw new Error("нет поля title");
}

beforeEach(() => {
  session.clear();
  listeners = [];
  const add = window.addEventListener.bind(window);
  vi.spyOn(window, "addEventListener").mockImplementation(
    (type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions) => {
      listeners.push([type, listener, options]);
      add(type, listener, options);
    },
  );
});

afterEach(() => {
  for (const [type, listener, options] of listeners) {
    window.removeEventListener(type, listener, options as boolean);
  }
  delete window.cvCrash;
  document.body.innerHTML = "";
  delete document.documentElement.dataset.theme;
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("crash screen", () => {
  it("shows a render error with its stack and copies the report", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    start();
    // React's development build also raises a render error on `window`.
    window.cvCrash?.started();
    render(
      <CrashBoundary>
        <Broken />
      </CrashBoundary>,
    );
    expect(screen.getByRole("alertdialog", { name: "Приложение сломалось" })).toBeInTheDocument();
    expect(reportText()).toContain("Error: нет поля title");
    expect(reportText()).toContain("CrashBoundary.test");
    expect(reportText()).toContain("Компоненты:");
    expect(reportText()).toContain("Браузер: TestBrowser/1.0");

    fireEvent.click(screen.getByRole("button", { name: "Скопировать" }));
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(reportText());
    expect(await screen.findByRole("button", { name: "Скопировано" })).toBeInTheDocument();
  });

  it("never puts login data into the report", () => {
    start({ href: "https://verse.test/app/#tgWebAppData=user%3D1%26hash%3Dsecret" });
    const error = new Error("bad https://verse.test/app/#tgWebAppData=user-secret and Bearer abc.secret");
    window.dispatchEvent(new ErrorEvent("error", { error, message: error.message }));
    expect(reportText()).toContain("Страница: https://verse.test/app/");
    expect(reportText()).not.toMatch(/secret|tgWebAppData/);
  });

  it("selects the text when the clipboard is closed", async () => {
    start();
    vi.mocked(navigator.clipboard.writeText).mockRejectedValue(new Error("denied"));
    window.cvCrash?.show(new Error("x"));
    fireEvent.click(screen.getByRole("button", { name: "Скопировать" }));
    expect(await screen.findByRole("button", { name: "Текст выделен, нажмите Ctrl+C" })).toBeInTheDocument();
    const area = screen.getByLabelText<HTMLTextAreaElement>("Отчёт об ошибке");
    expect(area.selectionEnd).toBe(area.value.length);
  });

  it("retries a failed bundle once without the service worker, then reports it", async () => {
    const { unregister } = start({ worker: true });
    failScript();
    await waitFor(() => expect(reload).toHaveBeenCalled());
    expect(unregister).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();

    failScript();
    expect(reportText()).toContain("Не загрузился файл приложения");
    expect(reportText()).toContain("/app/assets/index-new.js");
  });

  it("reports a page that does not start and steps back when it does", () => {
    vi.useFakeTimers();
    start();
    vi.advanceTimersByTime(20_000);
    expect(reportText()).toContain("не запустилось за 20 секунд");
    render(<CrashBoundary>готово</CrashBoundary>);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("leaves a working page alone after an error outside rendering", () => {
    start();
    render(<CrashBoundary>готово</CrashBoundary>);
    const error = new Error("click handler");
    window.dispatchEvent(new ErrorEvent("error", { error, message: error.message }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    // The log still helps when the page breaks later.
    window.cvCrash?.show(new Error("render"));
    expect(reportText()).toContain("Error: click handler");
  });
});
