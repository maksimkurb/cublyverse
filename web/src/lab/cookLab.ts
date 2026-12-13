/**
 * Pure helpers of the temporary F0-1 prototype page (`/lab/cook`). The page is
 * dev-only and is not part of the production bundle.
 */

/** Phrases the Vosk recogniser is restricted to (DESIGN §7). */
export const COOK_PHRASES = [
  "шеф дальше",
  "шеф назад",
  "шеф повтори",
  "шеф таймер на десять минут",
  "шеф таймер на пять минут",
  "шеф стоп таймер",
  "шеф сколько соли",
  "шеф сколько муки",
  "шеф какой шаг",
  "шеф отмена",
] as const;

/** Vosk grammar: the phrases plus the unknown-word sink, as a JSON array. */
export function buildGrammar(phrases: readonly string[] = COOK_PHRASES): string {
  return JSON.stringify([...phrases, "[unk]"]);
}

/** The grammar phrase equal to the recognised text, or null (unknown speech). */
export function matchPhrase(text: string, phrases: readonly string[] = COOK_PHRASES): string | null {
  const normal = text.trim().toLowerCase().replace(/\s+/g, " ");
  return phrases.find((phrase) => phrase === normal) ?? null;
}

/** Median of the numbers, or null for an empty list. */
export function median(values: readonly number[]): number | null {
  if (values.length === 0) {
    return null;
  }
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

/** Short platform label from the user agent and the Telegram bridge, if any. */
export function detectPlatform(userAgent: string, telegramPlatform?: string): string {
  const os = /android/i.test(userAgent)
    ? "Android"
    : /iphone|ipad|ipod/i.test(userAgent)
      ? "iOS"
      : /linux|windows|mac os/i.test(userAgent)
        ? "desktop"
        : "unknown";
  const app = telegramPlatform
    ? "Telegram"
    : /element/i.test(userAgent)
      ? "Element"
      : /chrome|crios/i.test(userAgent)
        ? "Chrome"
        : /safari/i.test(userAgent)
          ? "Safari"
          : "browser";
  return `${app} ${os}`;
}

export type Verdict = "yes" | "no" | "unknown";

/** Everything the report row is built from. */
export interface LabReport {
  platform: string;
  wakeLock: { supported: boolean; acquired: boolean; releasedOnHide: boolean | null; reacquired: boolean | null };
  mic: { ok: boolean | null; error: string };
  vosk: { loaded: boolean; utterances: number; matched: number; falsePerMinute: number | null };
  latencyMs: number | null;
  sizeMb: number | null;
  loadSeconds: number | null;
  timerSound: { open: Verdict; background: Verdict };
  timerVibration: { open: Verdict; background: Verdict };
}

const VERDICT = { yes: "да", no: "нет", unknown: "?" } as const;

function tri(value: boolean | null): string {
  return value === null ? "?" : value ? "да" : "нет";
}

/** One Markdown table row for the DESIGN §15 table. */
export function buildReport(r: LabReport): string {
  const wake = !r.wakeLock.supported
    ? "нет API"
    : `есть; захват ${tri(r.wakeLock.acquired)}; снят при сворачивании ${tri(r.wakeLock.releasedOnHide)}; повторный ${tri(r.wakeLock.reacquired)}`;
  const mic = r.mic.ok === null ? "?" : r.mic.ok ? "да" : `нет (${r.mic.error})`;
  const asr = !r.vosk.loaded
    ? "не загружено"
    : `${r.vosk.matched}/${r.vosk.utterances} фраз; ложных ${
        r.vosk.falsePerMinute === null ? "?" : r.vosk.falsePerMinute.toFixed(1)
      }/мин`;
  const latency = r.latencyMs === null ? "?" : `${Math.round(r.latencyMs)} мс`;
  const size =
    r.sizeMb === null
      ? "?"
      : `${r.sizeMb.toFixed(1)} МБ${r.loadSeconds === null ? "" : `, ${r.loadSeconds.toFixed(1)} с`}`;
  const sound = `откр. ${VERDICT[r.timerSound.open]}, фон ${VERDICT[r.timerSound.background]}`;
  const vib = `откр. ${VERDICT[r.timerVibration.open]}, фон ${VERDICT[r.timerVibration.background]}`;
  return `| ${[r.platform, wake, mic, asr, latency, size, sound, vib].join(" | ")} |`;
}
