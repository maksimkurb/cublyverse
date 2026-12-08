import type { Reminder } from "../../api/client";

/**
 * IANA time zone of the browser. Every save sends it: the user has no profile
 * zone, so a reminder always follows the clock of the device it was saved on.
 */
export function browserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** UTC offset of `zone` at the instant `at`, in minutes east of UTC. */
function offsetMinutes(zone: string, at: Date): number | null {
  try {
    const parts = new Map(
      new Intl.DateTimeFormat("en-US", {
        timeZone: zone,
        hourCycle: "h23",
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
      })
        .formatToParts(at)
        .map((part) => [part.type, Number(part.value)]),
    );
    const wall = Date.UTC(
      parts.get("year") ?? 0,
      (parts.get("month") ?? 1) - 1,
      parts.get("day") ?? 1,
      parts.get("hour") ?? 0,
      parts.get("minute") ?? 0,
    );
    const minute = Math.floor(at.getTime() / 60_000) * 60_000;
    return Math.round((wall - minute) / 60_000);
  } catch {
    return null;
  }
}

/**
 * Moves a wall clock `HH:MM` of `from` to the zone `to` at the instant `at`.
 * An unknown zone or a malformed time leaves the value as it is.
 */
export function convertClock(hhmm: string, from: string, to: string, at: Date = new Date()): string {
  if (from === to) {
    return hhmm;
  }
  const match = /^(\d{2}):(\d{2})$/.exec(hhmm);
  const fromOffset = offsetMinutes(from, at);
  const toOffset = offsetMinutes(to, at);
  if (!match || fromOffset === null || toOffset === null) {
    return hhmm;
  }
  const total = Number(match[1]) * 60 + Number(match[2]) - fromOffset + toOffset;
  const minutes = ((total % 1440) + 1440) % 1440;
  return `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
}

/**
 * Time of a reminder on the browser clock. The offsets are taken at the next
 * firing, so a reminder saved in another zone shows the hour it will really
 * arrive at.
 */
export function reminderLocalTime(
  reminder: Pick<Reminder, "time" | "timezone" | "next_due_at">,
  zone: string = browserTimezone(),
): string {
  const next = reminder.next_due_at ? new Date(reminder.next_due_at) : null;
  const at = next && !Number.isNaN(next.getTime()) ? next : new Date();
  return convertClock(reminder.time, reminder.timezone, zone, at);
}
