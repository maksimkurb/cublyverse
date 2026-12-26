// AG-UI agent of the shared assistant: an HttpAgent pointed at
// `POST /api/v1/assistant/chat`. The screen context travels in
// `forwardedProps`; it is read when the request goes out, so a chat that
// stays open while the user moves between screens always sends the current
// one. The Bearer token of the Telegram Mini App is attached the same way the
// API client does (a browser session rides the cookie).

import { HttpAgent } from "@ag-ui/client";

import { getSessionToken, notifyUnauthorized, refreshSessionToken } from "../auth/session";

export const ASSISTANT_CHAT_URL = "/api/v1/assistant/chat";

/** Where the user is: the screen is only a hint for the assistant. */
export interface AssistantContext {
  screen: string;
  workspaceId: string;
  week: string;
}

function browserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return "";
  }
}

/** The to-do list on the screen, or `all` over the overview of them. */
function openTodoList(): string | undefined {
  const params = new URLSearchParams(window.location.search);
  return params.get("tab") === "lists" ? (params.get("list") ?? "all") : undefined;
}

/** Adds the screen context to the AG-UI run body. */
export function withForwardedProps(body: string, context: AssistantContext): string {
  const input = JSON.parse(body) as Record<string, unknown>;
  input.forwardedProps = {
    ...(typeof input.forwardedProps === "object" && input.forwardedProps !== null ? input.forwardedProps : {}),
    screen: context.screen,
    workspace_id: context.workspaceId,
    week: context.week,
    timezone: browserTimezone(),
    todo_list: context.screen === "reminders" ? openTodoList() : undefined,
    // The `present` schema lives on the server; the browser only says it can draw cards.
    capabilities: ["present"],
  };
  return JSON.stringify(input);
}

/** Makes a fetch for the agent: context in the body, session auth, one 401 retry. */
export function createAssistantFetch(
  getContext: () => AssistantContext,
  fetchImpl: typeof fetch = (url, init) => globalThis.fetch(url, init),
): (url: string, init: RequestInit) => Promise<Response> {
  return async (url, init) => {
    const body = typeof init.body === "string" ? withForwardedProps(init.body, getContext()) : init.body;
    const send = (token: string | null) => {
      const headers = new Headers(init.headers);
      headers.set("Content-Type", "application/json");
      if (token) {
        headers.set("Authorization", `Bearer ${token}`);
      }
      return fetchImpl(url, { ...init, body, headers });
    };
    const token = getSessionToken();
    const response = await send(token);
    if (response.status !== 401) {
      return response;
    }
    if (token) {
      const fresh = await refreshSessionToken();
      if (fresh) {
        return send(fresh);
      }
    }
    notifyUnauthorized();
    return response;
  };
}

/** Creates the agent of one chat thread. */
export function createAssistantAgent(threadId: string, getContext: () => AssistantContext): HttpAgent {
  return new HttpAgent({
    url: ASSISTANT_CHAT_URL,
    threadId,
    fetch: createAssistantFetch(getContext),
  });
}

/** A fresh thread id the server accepts (8..64 of A-Za-z0-9_-). */
export function newThreadId(): string {
  return `t-${crypto.randomUUID()}`;
}
