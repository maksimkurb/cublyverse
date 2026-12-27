import type { HealthDiary } from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { dayLabel, readingValue, startOfDay } from "./format";

/** The main thing of «Сегодня», as a pure function of the diary. */
export interface HealthHero {
  mood: KubiMood;
  /** Kubi fill 0..1: the closer to the norm, the fuller. */
  fill: number;
  title: string;
  text: string;
}

const LOOK: Record<string, { mood: KubiMood; fill: number }> = {
  none: { mood: "calm", fill: 0.5 },
  ok: { mood: "glad", fill: 1 },
  low: { mood: "wait", fill: 0.4 },
  elevated: { mood: "calm", fill: 0.75 },
  raised: { mood: "wait", fill: 0.5 },
  high: { mood: "worry", fill: 0.25 },
  urgent: { mood: "worry", fill: 0.1 },
};

export function healthHero(diary: HealthDiary, now = new Date()): HealthHero {
  const { latest } = diary;
  if (!latest) {
    return diary.mine
      ? { mood: "calm", fill: 0.25, title: "Первый замер", text: "Впишите цифры, время поставится само" }
      : { mood: "calm", fill: 0.25, title: "Записей пока нет", text: "Здесь появятся замеры" };
  }
  const look = LOOK[latest.assessment.level] ?? LOOK.none;
  const today = startOfDay(new Date(latest.measured_at)).getTime() === startOfDay(now).getTime();
  const { title, text } = latest.assessment;
  // A dangerous reading of today speaks before the weekly hint.
  if (today && latest.assessment.level === "urgent") {
    return { ...look, title: `${title}: ${readingValue(latest)}`, text };
  }
  if (diary.hint) {
    return { mood: "worry", fill: 0.4, title: "Давление часто высокое", text: diary.hint };
  }
  if (!today) {
    const state = title ? `, ${title.toLowerCase()}` : "";
    return { mood: "calm", fill: 0.5, title: "Сегодня без замеров", text: `${dayLabel(latest.measured_at, now)}: ${readingValue(latest)}${state}` };
  }
  return { ...look, title: title ? `${readingValue(latest)}: ${title.toLowerCase()}` : readingValue(latest), text: text || "Так держать" };
}
