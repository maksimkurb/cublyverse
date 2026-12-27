import type { HealthDiary, HealthReading } from "../api/client";

/** Builds a blood pressure reading for tests. */
export function makeReading(overrides: Partial<HealthReading> = {}): HealthReading {
  return {
    id: "reading-1",
    kind: "pressure",
    measured_at: "2026-12-27T08:00:00+03:00",
    systolic: 146,
    diastolic: 88,
    pulse: 72,
    note: "",
    assessment: { level: "raised", title: "Повышено", text: "Выше нормы ВОЗ 140/90.", source: "ВОЗ" },
    ...overrides,
  };
}

/** Builds the caller's own diary for tests. */
export function makeDiary(overrides: Partial<HealthDiary> = {}): HealthDiary {
  return {
    owner_id: "me",
    display_name: "Иван",
    avatar_url: "",
    mine: true,
    assessed: true,
    goal: { systolic: 140, diastolic: 90 },
    ...overrides,
  };
}
