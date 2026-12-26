import { buildSavePlan, emptyFormValues, type ReminderFormValues, type SavePlanResult } from "./form";
import { browserTimezone } from "./zone";

/**
 * Reminders typed as one line, without the assistant: «завтра в 9 позвонить
 * маме» is split into the text and the moment. Only plain one-time phrases are
 * understood; anything repeating is left to the form.
 */
export interface QuickReminder {
  /** What is left of the line without the words about time. */
  text: string;
  /** When to remind, or null when the line names no time. */
  at: Date | null;
  /** «каждый день», «по будням»: the line needs the schedule form. */
  repeats: boolean;
}

/** One suggested moment. */
export interface QuickMoment {
  label: string;
  at: Date;
}

const NUMBER_WORDS: Record<string, number> = {
  один: 1, одну: 1, два: 2, две: 2, три: 3, четыре: 4, пять: 5, шесть: 6, семь: 7, восемь: 8, девять: 9, десять: 10,
  пятнадцать: 15, двадцать: 20, тридцать: 30, сорок: 40, пятьдесят: 50,
};
const WEEKDAYS = ["воскресенье", "понедельник", "вторник", "среду", "четверг", "пятницу", "субботу"];
const MONTHS = [
  "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря",
];
const DAY_PARTS: Record<string, number> = { утром: 9, днем: 13, вечером: 19 };

// `\b` knows only Latin letters. A lookbehind breaks old Safari, so the border
// before a phrase is a captured group.
const START = "(^|[\\s,])";
const END = "(?=[\\s,.!?]|$)";
const phrase = (body: string) => new RegExp(`${START}(?:${body})${END}`);

const REPEATS = phrase(
  "кажд(?:ый|ую|ое|ые|ого)|ежедневно|еженедельно|ежемесячно|ежегодно|по (?:будням|выходным|утрам|вечерам|понедельникам|вторникам|средам|четвергам|пятницам|субботам|воскресеньям)",
);
const AFTER = phrase(
  `через (?:(\\d{1,4}|${Object.keys(NUMBER_WORDS).join("|")}) )?(полчаса|мин(?:ут[уы]?)?|час(?:а|ов)?|день|дня|дней|недел[юи]|недель)`,
);
const DAY = phrase(`(сегодня|завтра|послезавтра)|во? (${WEEKDAYS.join("|")})|(\\d{1,2}) (${MONTHS.join("|")})`);
const CLOCK = phrase("(?:(?:в|к) )?(\\d{1,2})[:.](\\d{2})(?: (утра|дня|вечера|ночи))?");
const HOUR = phrase("(?:в|к) (\\d{1,2})(?: (?:часов|часа|час|ч))?(?: (утра|дня|вечера|ночи))?");
const PART = phrase(Object.keys(DAY_PARTS).join("|"));

function hourOf(raw: number, part: string | undefined): number {
  if ((part === "дня" || part === "вечера") && raw < 12) {
    return raw + 12;
  }
  return part === "ночи" && raw === 12 ? 0 : raw;
}

/** The whole minute at or after `date`. */
function ceilMinute(date: Date): Date {
  return new Date(Math.ceil(date.getTime() / 60_000) * 60_000);
}

function dayAt(now: Date, days: number, hour: number, minute = 0): Date {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, hour, minute);
}

/** Splits a typed line into the text and the moment. */
export function parseQuickReminder(input: string, now: Date = new Date()): QuickReminder {
  const original = input.replace(/\s+/g, " ").trim();
  // Same length as the original, so positions match.
  let rest = original.toLowerCase().replace(/ё/g, "е");
  let kept = original;
  const none: QuickReminder = { text: original, at: null, repeats: false };
  if (REPEATS.test(rest)) {
    return { ...none, repeats: true };
  }

  const cut = (match: RegExpExecArray) => {
    const from = match.index + match[1].length;
    const to = match.index + match[0].length;
    rest = `${rest.slice(0, from)}${rest.slice(to)}`;
    kept = `${kept.slice(0, from)}${kept.slice(to)}`;
  };
  const done = (at: Date): QuickReminder => {
    const text = kept
      .replace(/^\s*напомни(?:ть|те)?(?:\s+мне)?(?=\s|$)/i, "")
      .replace(/\s+/g, " ")
      .replace(/\s+([,.!?])/g, "$1")
      .replace(/^[\s,.]+|[\s,]+$/g, "");
    return { text: text ? text.charAt(0).toUpperCase() + text.slice(1) : original, at, repeats: false };
  };

  const after = AFTER.exec(rest);
  if (after) {
    const amount = after[2] === undefined ? 1 : (NUMBER_WORDS[after[2]] ?? Number(after[2]));
    const unit = after[3];
    if (unit === "полчаса" || unit.startsWith("мин") || unit.startsWith("час")) {
      const minutes = unit === "полчаса" ? 30 : unit.startsWith("мин") ? amount : amount * 60;
      cut(after);
      return done(ceilMinute(new Date(now.getTime() + minutes * 60_000)));
    }
  }

  let days: number | null = null;
  let date: Date | null = null;
  let weekday = false;
  if (after) {
    const amount = after[2] === undefined ? 1 : (NUMBER_WORDS[after[2]] ?? Number(after[2]));
    days = after[3].startsWith("нед") ? amount * 7 : amount;
    cut(after);
  } else {
    const day = DAY.exec(rest);
    if (day) {
      if (day[2]) {
        days = { сегодня: 0, завтра: 1, послезавтра: 2 }[day[2]] ?? 0;
      } else if (day[3]) {
        days = (WEEKDAYS.indexOf(day[3]) - now.getDay() + 7) % 7;
        weekday = true;
      } else {
        date = new Date(now.getFullYear(), MONTHS.indexOf(day[5]), Number(day[4]));
        if (date.getDate() !== Number(day[4])) {
          return none;
        }
      }
      cut(day);
    }
  }
  const hasDay = days !== null || date !== null;

  let hour: number | null = null;
  let minute = 0;
  const clock = CLOCK.exec(rest);
  const bare = clock ? null : HOUR.exec(rest);
  if (clock) {
    hour = hourOf(Number(clock[2]), clock[4]);
    minute = Number(clock[3]);
    cut(clock);
  } else if (bare) {
    // «купить хлеб в 2 магазинах» is not a time: a lone hour counts beside a
    // day, with «утра/вечера», or at the edge of the line.
    const edge = bare.index === 0 || bare.index + bare[0].length === rest.trimEnd().length;
    if (hasDay || bare[3] || edge) {
      hour = hourOf(Number(bare[2]), bare[3]);
      cut(bare);
    }
  }
  if (hour === null) {
    const part = PART.exec(rest);
    if (part) {
      hour = DAY_PARTS[part[0].trim().replace(/^,/, "").trim()] ?? null;
      cut(part);
    }
  }
  if (hour !== null && (hour > 23 || minute > 59)) {
    return none;
  }
  if (!hasDay && hour === null) {
    return none;
  }
  if (days === 0 && !weekday && hour === null) {
    // «сегодня» alone names no moment.
    return none;
  }

  const at = date
    ? new Date(date.getFullYear(), date.getMonth(), date.getDate(), hour ?? 9, minute)
    : dayAt(now, days ?? 0, hour ?? 9, minute);
  if (at.getTime() <= now.getTime()) {
    if (date) {
      at.setFullYear(at.getFullYear() + 1);
    } else if (weekday) {
      at.setDate(at.getDate() + 7);
    } else if (!hasDay) {
      at.setDate(at.getDate() + 1);
    } else {
      return none;
    }
  }
  return done(at);
}

/** Moments offered while the line names none; the first is the default. */
export function quickMoments(now: Date = new Date()): QuickMoment[] {
  return [
    { label: "Через час", at: ceilMinute(new Date(now.getTime() + 3_600_000)) },
    ...(now.getHours() < 18 ? [{ label: "Сегодня в 19:00", at: dayAt(now, 0, 19) }] : []),
    { label: "Завтра в 9:00", at: dayAt(now, 1, 9) },
  ];
}

const two = (value: number) => String(value).padStart(2, "0");

/** Form values of a one-time reminder at a moment of the browser clock. */
export function quickFormValues(text: string, at: Date): ReminderFormValues {
  return {
    ...emptyFormValues(),
    text,
    scheduleKind: "once",
    startDate: `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}`,
    times: [`${two(at.getHours())}:${two(at.getMinutes())}`],
  };
}

/** The request that creates it. */
export function quickPlan(text: string, at: Date): SavePlanResult {
  return buildSavePlan(quickFormValues(text, at), browserTimezone());
}
