import type { HealthMetric, HealthReading } from "../../api/client";
import { plural } from "../../ui/plural";

/** IANA zone of the browser: the server cuts days and months by it. */
export const browserTimezone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "Europe/Moscow";

/** Digits after the comma a metric is shown with. */
export const digitsOf = (metric: HealthMetric) => (metric === "glucose" || metric === "weight" ? 1 : 0);

/** A number the Russian way: 5,6. */
export function number(value: number, digits = 0): string {
  return value.toLocaleString("ru-RU", { minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false });
}

export const readingsCount = (count: number) => `${count} ${plural(count, "замер", "замера", "замеров")}`;

/** The pulse is measured with the pressure and shown with it, not on a tab of its own. */
export const METRICS: ReadonlyArray<{ value: HealthMetric; label: string }> = [
  { value: "pressure", label: "Давление" },
  { value: "glucose", label: "Сахар" },
  { value: "weight", label: "Вес" },
];

/** Names of the lines a metric consists of, in the order of their colours. */
export const LINES: Record<HealthMetric, ReadonlyArray<{ key: string; label: string }>> = {
  pressure: [
    { key: "systolic", label: "Верхнее" },
    { key: "diastolic", label: "Нижнее" },
  ],
  pulse: [{ key: "pulse", label: "Пульс" }],
  glucose: [
    { key: "fasting", label: "Натощак" },
    { key: "after_meal", label: "Через 2 ч после еды" },
    { key: "other", label: "В другое время" },
  ],
  weight: [{ key: "weight", label: "Вес" }],
};

export const lineLabel = (metric: HealthMetric, key: string) => [...LINES[metric], ...LINES.pulse].find((line) => line.key === key)?.label ?? key;

/** The moments of a blood sugar reading. */
export const GLUCOSE_WHEN = [
  { value: "fasting", label: "Натощак" },
  { value: "after_meal", label: "Через 2 ч после еды" },
  { value: "other", label: "В другое время" },
] as const;

/** The value of a reading: «134/84», «5,6 ммоль/л», «78,4 кг». */
export function readingValue(reading: HealthReading): string {
  switch (reading.kind) {
    case "pressure":
      return `${reading.systolic}/${reading.diastolic}`;
    case "glucose":
      return `${number(reading.glucose ?? 0, 1)} ммоль/л`;
    default:
      return `${number(reading.weight_kg ?? 0, 1)} кг`;
  }
}

/** What goes with the value: the pulse or the moment of the blood sugar, then the note. */
export function readingDetails(reading: HealthReading): string {
  const parts: string[] = [];
  if (reading.pulse) {
    parts.push(`пульс ${reading.pulse}`);
  }
  if (reading.glucose_when) {
    parts.push(lineLabel("glucose", reading.glucose_when).toLowerCase());
  }
  if (reading.note) {
    parts.push(reading.note);
  }
  return parts.join(" · ");
}

export function timeLabel(at: string | Date): string {
  return new Date(at).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" });
}

export function startOfDay(at: Date): Date {
  return new Date(at.getFullYear(), at.getMonth(), at.getDate());
}

/** «Сегодня», «Вчера», «24 декабря» or «24 декабря 2025». */
export function dayLabel(at: string | Date, now = new Date()): string {
  const date = new Date(at);
  const days = Math.round((startOfDay(now).getTime() - startOfDay(date).getTime()) / 86_400_000);
  if (days === 0) {
    return "Сегодня";
  }
  if (days === 1) {
    return "Вчера";
  }
  return dateLabel(date, now);
}

/** A date with the year only when it is not the current one. */
export function dateLabel(date: Date, now = new Date()): string {
  const text = date.toLocaleDateString("ru-RU", {
    day: "numeric",
    month: "long",
    ...(date.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
  return text.replace(" г.", "");
}

/** Readings by calendar day, in the given order. */
export function groupByDay(readings: HealthReading[], now = new Date()): Array<{ key: string; label: string; items: HealthReading[] }> {
  const groups: Array<{ key: string; label: string; items: HealthReading[] }> = [];
  for (const reading of readings) {
    const key = startOfDay(new Date(reading.measured_at)).toISOString();
    const last = groups[groups.length - 1];
    if (last?.key === key) {
      last.items.push(reading);
    } else {
      groups.push({ key, label: dayLabel(reading.measured_at, now), items: [reading] });
    }
  }
  return groups;
}
