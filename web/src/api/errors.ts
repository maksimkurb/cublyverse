import type { ApiError } from "./client";

const NETWORK_MESSAGE = "Нет сети. Проверьте подключение и повторите.";
const FALLBACK_MESSAGE = "Не удалось выполнить запрос";

/**
 * Turns an API error object, an `Error` or anything else into a message.
 * Network failures (`TypeError` from fetch) get the offline wording; a
 * Russian server message passes through, anything else falls back to the
 * generic Russian text instead of leaking an English engine message.
 */
export function describeApiError(cause: unknown): string {
  if (cause instanceof TypeError) {
    return NETWORK_MESSAGE;
  }
  const message =
    cause instanceof Error
      ? cause.message
      : cause && typeof cause === "object" && "message" in cause
        ? (cause as ApiError).message
        : null;
  if (typeof message === "string" && message.trim() !== "") {
    if (/failed to fetch|networkerror|load failed/i.test(message)) {
      return NETWORK_MESSAGE;
    }
    if (/[а-яё]/i.test(message)) {
      return message;
    }
  }
  return FALLBACK_MESSAGE;
}
