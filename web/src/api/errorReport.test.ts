import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { setSessionToken } from "../auth/session";
import { installErrorReporting, MAX_REPORTS, reportClientError, resetErrorReporting } from "./errorReport";

const fetchMock = vi.fn();
let remove: (() => void) | undefined;

const bodies = () => fetchMock.mock.calls.map(([, init]) => JSON.parse((init as RequestInit).body as string));

function reject(reason: unknown) {
  const event = new Event("unhandledrejection");
  Object.defineProperty(event, "reason", { value: reason });
  window.dispatchEvent(event);
}

beforeEach(() => {
  resetErrorReporting();
  fetchMock.mockReset().mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  remove?.();
  remove = undefined;
  setSessionToken(null);
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("client error reports", () => {
  it("sends the error with the cookie and the path without query and hash", () => {
    window.history.replaceState(null, "", "/app/food?invite=secret#tgWebAppData=secret");
    reportClientError(new TypeError("ops is not iterable"), { kind: "render", componentStack: "\n at Card" });
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe("/api/v1/client-errors");
    expect(init).toMatchObject({ method: "POST", keepalive: true, credentials: "same-origin" });
    expect((init as RequestInit).headers).toEqual({ "Content-Type": "application/json" });
    const [body] = bodies();
    expect(body).toMatchObject({
      kind: "render",
      message: "TypeError: ops is not iterable",
      component_stack: "\n at Card",
      path: "/app/food",
    });
    expect(JSON.stringify(body)).not.toContain("secret");
  });

  it("uses the Bearer token of the Mini App", () => {
    setSessionToken("tok");
    reportClientError(new Error("x"), { kind: "error" });
    expect((fetchMock.mock.calls[0]![1] as RequestInit).headers).toMatchObject({ Authorization: "Bearer tok" });
  });

  it("removes credentials and quoted input from the texts", () => {
    const error = new SyntaxError(`Unexpected token 'д', "давление 120" is not valid JSON`);
    error.stack = "at f (https://verse.test/app/x.js?sig=secret:1:2) Bearer secret.token";
    reportClientError(error, { kind: "error" });
    const text = JSON.stringify(bodies()[0]);
    expect(text).not.toMatch(/secret|давление/);
    expect(bodies()[0].stack).toContain("https://verse.test/app/x.js:1:2");
  });

  it("never sends the content of a thrown value that is not an error", () => {
    remove = installErrorReporting();
    reject("мой приватный текст");
    reject({ weight: 80 });
    expect(bodies().map((b) => b.message)).toEqual(["Non-Error thrown: string", "Non-Error thrown: object"]);
  });

  it("catches window errors and rejected promises", () => {
    remove = installErrorReporting();
    window.dispatchEvent(new ErrorEvent("error", { error: new Error("boom"), message: "boom" }));
    reject(new RangeError("late"));
    expect(bodies().map((b) => [b.kind, b.message])).toEqual([
      ["error", "Error: boom"],
      ["unhandledrejection", "RangeError: late"],
    ]);
  });

  it("skips noise", () => {
    remove = installErrorReporting();
    const extension = new Error("from an extension");
    extension.stack = "at x (chrome-extension://abc/content.js:1:1)";
    reportClientError(extension, { kind: "error" });
    reportClientError(new Error("y"), { kind: "error", filename: "moz-extension://abc/a.js" });
    reject(new DOMException("The user aborted a request.", "AbortError"));
    reject({ code: "not_found", message: "Не найдено" });
    reject(new TypeError("Failed to fetch"));
    reject(new TypeError("NetworkError when attempting to fetch resource."));
    window.dispatchEvent(new ErrorEvent("error", { message: "ResizeObserver loop limit exceeded" }));
    window.dispatchEvent(new ErrorEvent("error", { message: "Script error." }));
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("sends the same error once and stops after the cap", () => {
    const error = new Error("again");
    reportClientError(error, { kind: "error" });
    reportClientError(error, { kind: "render" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    for (let i = 0; i < MAX_REPORTS * 2; i += 1) {
      reportClientError(new Error(`e${i}`), { kind: "error" });
    }
    expect(fetchMock).toHaveBeenCalledTimes(MAX_REPORTS);
  });

  it("does not throw or loop when sending fails", async () => {
    remove = installErrorReporting();
    fetchMock.mockRejectedValue(new Error("server down"));
    expect(() => reportClientError(new Error("a"), { kind: "error" })).not.toThrow();
    fetchMock.mockImplementation(() => {
      throw new Error("no fetch");
    });
    expect(() => reportClientError(new Error("b"), { kind: "error" })).not.toThrow();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
