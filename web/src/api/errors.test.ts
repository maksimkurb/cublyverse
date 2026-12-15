import { describe, expect, it } from "vitest";

import { describeApiError } from "./errors";

describe("describeApiError", () => {
  it("maps a fetch TypeError to the offline wording", () => {
    expect(describeApiError(new TypeError("Failed to fetch"))).toBe("Нет сети. Проверьте подключение и повторите.");
  });

  it("maps an English network engine message to the offline wording", () => {
    expect(describeApiError(new Error("Load failed"))).toBe("Нет сети. Проверьте подключение и повторите.");
  });

  it("keeps a Russian server message", () => {
    expect(describeApiError({ message: "Слот уже занят." })).toBe("Слот уже занят.");
    expect(describeApiError(new Error("Не удалось открыть рецепт."))).toBe("Не удалось открыть рецепт.");
  });

  it("falls back to generic Russian for other English or empty messages", () => {
    expect(describeApiError(new Error("boom"))).toBe("Не удалось выполнить запрос");
    expect(describeApiError({ message: "" })).toBe("Не удалось выполнить запрос");
    expect(describeApiError(null)).toBe("Не удалось выполнить запрос");
    expect(describeApiError("boom")).toBe("Не удалось выполнить запрос");
  });
});
