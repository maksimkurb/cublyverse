import type { Reminder } from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { WEEKDAY_LABELS } from "./format";

/**
 * The one main thing of the reminders screen, as a pure function of the list
 * and the current moment (unit-tested in hero.test.ts).
 *
 * Priority: the oldest reminder still waiting for a confirmation (there is
 * no undo for a completed occurrence, so the hero only offers «Выполнено»);
 * otherwise the nearest upcoming firing; otherwise calm.
 */

export interface ReminderHero {
  mood: KubiMood;
  /** Kubi fill 0..1. */
  fill: number;
  title: string;
  text: string;
  /** The reminder the hero speaks about, or null when calm. */
  reminderId: string | null;
  /** True when the hero waits for a confirmation. */
  pending: boolean;
  /** Accessible label for the cube. */
  kubiLabel: string;
}

function timeOfDay(date: Date): string {
  return new Intl.DateTimeFormat("ru-RU", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(date);
}

/** «09:30» for today, otherwise «вчера, 09:30»-style day and time. */
export function momentLabel(iso: string, now: Date = new Date()): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return "";
  }
  return dayKey(date) === dayKey(now) ? timeOfDay(date) : `${formatDay(date)}, ${timeOfDay(date)}`;
}

/** The hero of the reminders screen for a given list and moment. */
export function pickHero(reminders: Reminder[], now: Date = new Date()): ReminderHero {
  const pending = reminders
    .filter((reminder) => reminder.active_occurrence)
    .sort(
      (a, b) =>
        new Date(a.active_occurrence!.scheduled_at).getTime() -
        new Date(b.active_occurrence!.scheduled_at).getTime(),
    );
  const oldest = pending[0];
  if (oldest) {
    const at = momentLabel(oldest.active_occurrence!.scheduled_at, now);
    return {
      mood: "wait",
      fill: 0,
      title: oldest.message,
      text: at ? `Ждёт отметки с ${at}` : "Ждёт отметки",
      reminderId: oldest.id,
      pending: true,
      kubiLabel: "Куби ждёт отметки",
    };
  }

  const upcoming = reminders
    .filter((reminder) => reminder.enabled && !reminder.finished && reminder.next_due_at)
    .sort((a, b) => new Date(a.next_due_at!).getTime() - new Date(b.next_due_at!).getTime());
  const next = upcoming[0];
  if (next) {
    const date = new Date(next.next_due_at!);
    const when = Number.isNaN(date.getTime()) ? "" : `${dayLabel(date, now)} в ${timeOfDay(date)}`;
    return {
      mood: "calm",
      fill: 0.5,
      title: next.message,
      text: when || "Скоро напомнит",
      reminderId: next.id,
      pending: false,
      kubiLabel: "Куби спокоен, напоминание впереди",
    };
  }

  return {
    mood: "calm",
    fill: 0.25,
    title: "Всё спокойно",
    text: "Ближайших напоминаний нет",
    reminderId: null,
    pending: false,
    kubiLabel: "Куби спокоен",
  };
}

export interface ReminderGroup {
  key: string;
  label: string;
  items: Reminder[];
}

/** Local calendar-day key (`YYYY-MM-DD`) of an instant in the browser zone. */
function dayKey(date: Date): string {
  const parts = new Map(
    new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit" })
      .formatToParts(date)
      .map((part) => [part.type, part.value]),
  );
  return `${parts.get("year")}-${parts.get("month")}-${parts.get("day")}`;
}

function formatDay(date: Date): string {
  return new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "long" }).format(date);
}

function dayLabel(date: Date, now: Date): string {
  const key = dayKey(date);
  const today = dayKey(now);
  const tomorrowDate = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 12);
  if (key === today) {
    return "Сегодня";
  }
  if (key === dayKey(tomorrowDate)) {
    return "Завтра";
  }
  const label = new Intl.DateTimeFormat("ru-RU", {
    weekday: "long",
    day: "numeric",
    month: "long",
  }).format(date);
  return label.charAt(0).toUpperCase() + label.slice(1);
}

/**
 * Groups reminders by the local day of their next firing (pending ones by
 * the day they fired). Disabled and finished reminders go last under
 * «Выключены». Groups and rows are chronological.
 */
export function groupReminders(reminders: Reminder[], now: Date = new Date()): ReminderGroup[] {
  const byDay = new Map<string, { label: string; items: Array<{ reminder: Reminder; at: number }> }>();
  const off: Reminder[] = [];

  for (const reminder of reminders) {
    const iso = reminder.active_occurrence?.scheduled_at ?? reminder.next_due_at;
    const date = iso ? new Date(iso) : null;
    if (!reminder.enabled || reminder.finished || !date || Number.isNaN(date.getTime())) {
      off.push(reminder);
      continue;
    }
    const key = dayKey(date);
    const group = byDay.get(key) ?? { label: dayLabel(date, now), items: [] };
    group.items.push({ reminder, at: date.getTime() });
    byDay.set(key, group);
  }

  const groups: ReminderGroup[] = [...byDay.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, group]) => ({
      key,
      label: group.label,
      items: group.items.sort((a, b) => a.at - b.at).map((item) => item.reminder),
    }));
  if (off.length > 0) {
    groups.push({ key: "off", label: "Выключены", items: off.sort((a, b) => a.time.localeCompare(b.time)) });
  }
  return groups;
}

/** The visible second line of a row: the rule in a few words. */
export function shortSchedule(reminder: Reminder): string {
  const interval = Math.max(1, reminder.interval || 1);
  switch (reminder.schedule_kind) {
    case "once":
      return "один раз";
    case "daily":
      return interval === 1 ? "каждый день" : `раз в ${interval} дн.`;
    case "weekly": {
      const days =
        reminder.schedule_days.length === 7
          ? "каждый день"
          : [...reminder.schedule_days]
              .sort((a, b) => a - b)
              .map((day) => WEEKDAY_LABELS[day - 1]?.toLowerCase())
              .filter(Boolean)
              .join(", ");
      return interval === 1 ? days : `${days}, раз в ${interval} нед.`;
    }
    case "monthly": {
      const position = reminder.month_week_position;
      let days: string;
      if (position !== null && position !== undefined) {
        const weekday = WEEKDAY_LABELS[(reminder.month_weekday ?? 1) - 1]?.toLowerCase();
        days = `${position === -1 ? "последний" : `${position}-й`} ${weekday} месяца`;
      } else {
        days = `${reminder.schedule_days.join(", ")} числа`;
      }
      return interval === 1 ? days : `${days}, раз в ${interval} мес.`;
    }
    case "yearly":
      return interval === 1 ? "каждый год" : `раз в ${interval} г.`;
    default:
      return "";
  }
}
