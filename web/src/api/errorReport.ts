// Sends JavaScript crashes of the WebApp to the server log
// (`POST /api/v1/client-errors`). The app holds health data and private texts,
// so a report carries the error, its stacks, the page path and the bundle name,
// and nothing else: no query string, hash, request bodies or thrown values.
// Reporting never throws, never blocks and never reports its own failure.

import { getSessionToken } from "../auth/session";
import type { components } from "./schema";

type Report = components["schemas"]["ClientErrorReport"];

export const CLIENT_ERRORS_URL = "/api/v1/client-errors";

/** Most reports one page load sends. */
export const MAX_REPORTS = 10;

const NETWORK = /^(TypeError: )?(failed to fetch|load failed|network ?error|network request failed|networkerror when attempting)/i;
const EXTENSION = /[a-z]+(-web)?-extension:\/\//i;

const sent = new Set<string>();
let count = 0;

/** Forgets what was sent; a new page load does the same. */
export function resetErrorReporting(): void {
  sent.clear();
  count = 0;
}

/** Removes what must not leave the browser from a message or a stack. */
function scrub(text: string): string {
  return (
    text
      // A JSON parse error quotes the text it failed on.
      .replace(/, (\.\.\.)?"[\s\S]*"(\.\.\.)? is not valid JSON/g, ', "…" is not valid JSON')
      .replace(/(https?:\/\/[^\s?#)"']+)[?#][^\s):"']*/g, "$1")
      .replace(/(bearer\s+|cv_pat_|(?:token|hash|signature|code|initdata)=|tgWebApp\w+=)[^\s&)"']+/gi, "$1***")
  );
}

interface Described {
  message: string;
  stack: string;
}

/**
 * The message and stack of a thrown value, or null for noise: aborted and
 * failed requests and the API error answers the UI already shows. Any other
 * value that is not an error gives only its type, its content may be private.
 */
function describe(error: unknown): Described | null {
  if (typeof error === "string") {
    return { message: "Non-Error thrown: string", stack: "" };
  }
  if (typeof error !== "object" || error === null) {
    return { message: `Non-Error thrown: ${error === null ? "null" : typeof error}`, stack: "" };
  }
  const { name, message, stack, code } = error as { name?: unknown; message?: unknown; stack?: unknown; code?: unknown };
  if (name === "AbortError") {
    return null;
  }
  // The error body of the API: `{code, message}`.
  if (!(error instanceof Error) && typeof code === "string" && typeof message === "string") {
    return null;
  }
  if (typeof message !== "string") {
    return { message: "Non-Error thrown: object", stack: "" };
  }
  return {
    message: `${typeof name === "string" && name !== "" ? name : "Error"}: ${message}`,
    stack: typeof stack === "string" ? stack : "",
  };
}

function bundleName(): string {
  const src = document.querySelector('script[type="module"][src]')?.getAttribute("src") ?? "";
  return src.split("?")[0] ?? "";
}

function send(report: Report): void {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = getSessionToken();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  // Plain fetch, not the API client: a 401 must not start a sign-in from here.
  void globalThis
    .fetch(CLIENT_ERRORS_URL, {
      method: "POST",
      headers,
      body: JSON.stringify(report),
      credentials: "same-origin",
      keepalive: true,
    })
    .catch(() => undefined);
}

export interface ReportOptions {
  kind: Report["kind"];
  componentStack?: string | null;
  /** Script the `error` event points at. */
  filename?: string;
}

export function reportClientError(error: unknown, options: ReportOptions): void {
  try {
    const described = describe(error);
    if (!described || count >= MAX_REPORTS) {
      return;
    }
    const { message, stack } = described;
    if (
      /ResizeObserver loop/i.test(message) ||
      NETWORK.test(message.replace(/^Error: /, "")) ||
      EXTENSION.test(stack) ||
      EXTENSION.test(options.filename ?? "")
    ) {
      return;
    }
    const key = `${message}\n${stack.slice(0, 500)}`;
    if (sent.has(key)) {
      return;
    }
    sent.add(key);
    count += 1;
    send({
      kind: options.kind,
      message: scrub(message).slice(0, 1000),
      stack: scrub(stack).slice(0, 8000),
      component_stack: options.componentStack ? scrub(options.componentStack).slice(0, 4000) : undefined,
      path: window.location.pathname.slice(0, 500),
      app_version: bundleName().slice(0, 200) || undefined,
    });
  } catch {
    // Reporting is best effort: it must not add a second failure.
  }
}

/** Listens for errors nothing else caught; returns the removal (tests). */
export function installErrorReporting(): () => void {
  const onError = (event: ErrorEvent) => {
    // A cross-origin script gives only this, with nothing to fix it by.
    if (!event.error && (!event.message || event.message === "Script error.")) {
      return;
    }
    reportClientError(event.error ?? new Error(event.message), { kind: "error", filename: event.filename });
  };
  const onRejection = (event: PromiseRejectionEvent) => {
    reportClientError(event.reason, { kind: "unhandledrejection" });
  };
  window.addEventListener("error", onError);
  window.addEventListener("unhandledrejection", onRejection);
  return () => {
    window.removeEventListener("error", onError);
    window.removeEventListener("unhandledrejection", onRejection);
  };
}
