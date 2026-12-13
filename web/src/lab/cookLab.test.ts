import { describe, expect, it } from "vitest";

import { buildGrammar, buildReport, COOK_PHRASES, detectPlatform, matchPhrase, median, type LabReport } from "./cookLab";

describe("cookLab", () => {
  it("builds a grammar with the unknown sink", () => {
    const grammar = JSON.parse(buildGrammar()) as string[];
    expect(grammar).toHaveLength(COOK_PHRASES.length + 1);
    expect(grammar.at(-1)).toBe("[unk]");
  });

  it("matches recognised text to a phrase", () => {
    expect(matchPhrase("  Шеф  дальше ")).toBe("шеф дальше");
    expect(matchPhrase("[unk]")).toBeNull();
    expect(matchPhrase("")).toBeNull();
  });

  it("computes the median", () => {
    expect(median([])).toBeNull();
    expect(median([3, 1, 2])).toBe(2);
    expect(median([1, 2, 3, 4])).toBe(2.5);
  });

  it("detects the platform", () => {
    expect(detectPlatform("Mozilla/5.0 (Linux; Android 14) Chrome/120", "android")).toBe("Telegram Android");
    expect(detectPlatform("Mozilla/5.0 (iPhone; CPU iPhone OS 17) Safari/604")).toBe("Safari iOS");
  });

  it("formats one table row", () => {
    const report: LabReport = {
      platform: "Chrome Android",
      wakeLock: { supported: true, acquired: true, releasedOnHide: true, reacquired: true },
      mic: { ok: true, error: "" },
      vosk: { loaded: true, utterances: 10, matched: 9, falsePerMinute: 0.2 },
      latencyMs: 412.4,
      sizeMb: 44.6,
      loadSeconds: 8.26,
      timerSound: { open: "yes", background: "no" },
      timerVibration: { open: "yes", background: "unknown" },
    };
    const row = buildReport(report);
    expect(row.startsWith("| Chrome Android | есть; захват да")).toBe(true);
    expect(row).toContain("9/10 фраз; ложных 0.2/мин");
    expect(row).toContain("412 мс");
    expect(row).toContain("44.6 МБ, 8.3 с");
    expect(row.endsWith("фон ? |")).toBe(true);
  });
});
