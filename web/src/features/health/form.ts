import type { HealthKind, HealthReading, HealthReadingInput } from "../../api/client";
import { number } from "./format";

/** What is typed in the form of a reading. */
export interface ReadingForm {
  kind: HealthKind;
  systolic: string;
  diastolic: string;
  pulse: string;
  glucose: string;
  /** Never chosen in advance: a wrong moment means a wrong norm. */
  when: "" | "fasting" | "after_meal" | "other";
  weight: string;
  note: string;
  /** Value of a datetime-local input; empty means now. */
  at: string;
}

export function emptyForm(kind: HealthKind): ReadingForm {
  return { kind, systolic: "", diastolic: "", pulse: "", glucose: "", when: "", weight: "", note: "", at: "" };
}

const two = (value: number) => String(value).padStart(2, "0");

/** A moment as the value of a datetime-local input. */
export function localInput(date: Date): string {
  return `${date.getFullYear()}-${two(date.getMonth() + 1)}-${two(date.getDate())}T${two(date.getHours())}:${two(date.getMinutes())}`;
}

export function formOf(reading: HealthReading): ReadingForm {
  return {
    kind: reading.kind,
    systolic: String(reading.systolic ?? ""),
    diastolic: String(reading.diastolic ?? ""),
    pulse: String(reading.pulse ?? ""),
    glucose: reading.glucose === undefined ? "" : number(reading.glucose, 1),
    when: reading.glucose_when ?? "",
    weight: reading.weight_kg === undefined ? "" : number(reading.weight_kg, 1),
    note: reading.note,
    at: localInput(new Date(reading.measured_at)),
  };
}

/** A typed number; the comma and the point mean the same. Null when it is not one. */
export function parseNumber(text: string): number | null {
  const value = text.trim().replace(",", ".");
  return /^\d+(\.\d+)?$/.test(value) ? Number(value) : null;
}

/** The request body, or what is missing, in words. Ranges are checked by the server. */
export function readingInput(form: ReadingForm): { input: HealthReadingInput } | { error: string } {
  const common = {
    kind: form.kind,
    note: form.note.trim(),
    ...(form.at ? { measured_at: new Date(form.at).toISOString() } : {}),
  };
  switch (form.kind) {
    case "pressure": {
      const systolic = parseNumber(form.systolic);
      const diastolic = parseNumber(form.diastolic);
      const pulse = form.pulse.trim() ? parseNumber(form.pulse) : undefined;
      if (systolic === null || diastolic === null) {
        return { error: "Впишите верхнее и нижнее давление." };
      }
      if (pulse === null) {
        return { error: "Пульс должен быть числом." };
      }
      if (![systolic, diastolic, pulse ?? 0].every(Number.isInteger)) {
        return { error: "Давление и пульс пишут целыми числами." };
      }
      return { input: { ...common, systolic, diastolic, ...(pulse === undefined ? {} : { pulse }) } };
    }
    case "glucose": {
      const glucose = parseNumber(form.glucose);
      if (glucose === null) {
        return { error: "Впишите сахар в ммоль/л, например 5,6." };
      }
      if (!form.when) {
        return { error: "Выберите, когда измеряли сахар: от этого зависит норма." };
      }
      return { input: { ...common, glucose, glucose_when: form.when } };
    }
    default: {
      const weight_kg = parseNumber(form.weight);
      return weight_kg === null ? { error: "Впишите вес в килограммах." } : { input: { ...common, weight_kg } };
    }
  }
}

/** Body that stores a deleted reading again. */
export function inputOf(reading: HealthReading): HealthReadingInput {
  const { kind, measured_at, systolic, diastolic, pulse, glucose, glucose_when, weight_kg, note } = reading;
  return { kind, measured_at, systolic, diastolic, pulse, glucose, glucose_when, weight_kg, note };
}

/**
 * Whether the digits already make a whole pressure or pulse, so the focus can
 * go on: three digits, or two when the first is 3–9 (nobody has 300 or more).
 */
export const isWholeValue = (text: string) => /^([12]\d\d|[3-9]\d)$/.test(text);
