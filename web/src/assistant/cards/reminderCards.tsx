// Ready cards of the reminder tools.

import { useState } from "react";

import type { Reminder } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useDeleteReminder, useRemindersQuery, useSetReminderEnabled } from "../../features/reminders/data";
import { describeSchedule, formatDateTime } from "../../features/reminders/format";
import { useHost } from "../../host/HostContext";
import { IconBell } from "../../ui/icons";
import { AssistantCard, CardBody, CardPill, CardRow, type CardAction, type CardBlock } from "./AssistantCard";
import { needList, UnreadableResult, useCardNavigate, type ToolCardProps } from "./env";
import { parseReminders, toReminder, type ReminderView } from "./shapes";
import { UndoNotes, useCardUndo } from "./undo";

const REMINDERS = "/reminders";

const WEEKDAY_NUMBER: Record<string, number> = { mon: 1, tue: 2, wed: 3, thu: 4, fri: 5, sat: 6, sun: 7 };

/** The reminder in the shape of the app API, so the app's own schedule wording applies. */
export function asApiReminder(r: ReminderView): Reminder {
  const monthly = r.repeat === "monthly";
  const days = monthly
    ? r.monthDays
    : r.weekdays.flatMap((d) => WEEKDAY_NUMBER[d.toLowerCase().slice(0, 3)] ?? (Number(d) >= 1 && Number(d) <= 7 ? Number(d) : []));
  const nth = r.nthPosition !== null;
  return {
    space_id: r.spaceId,
    author_id: "",
    recipient_ids: [],
    id: r.id,
    message: r.message,
    timezone: r.timezone || "UTC",
    schedule_kind: r.repeat as Reminder["schedule_kind"],
    schedule_days: nth ? [] : days,
    interval: r.interval,
    month_week_position: nth ? r.nthPosition : null,
    month_weekday: nth ? (WEEKDAY_NUMBER[r.nthWeekday.toLowerCase().slice(0, 3)] ?? (Number(r.nthWeekday) || 1)) : null,
    start_date: r.startDate,
    end_kind: r.until ? "until" : r.count > 0 ? "count" : "none",
    end_date: r.until || null,
    end_count: r.count > 0 ? r.count : null,
    occurrences_fired: 0,
    finished: r.finished,
    finished_at: null,
    time: r.time.slice(0, 5),
    repeat_minutes: r.repeatMinutes,
    enabled: r.enabled,
    next_due_at: r.nextDueAt || null,
    last_error: null,
    created_at: "",
    updated_at: "",
  };
}

function schedule(r: ReminderView): string {
  try {
    return describeSchedule(asApiReminder(r));
  } catch {
    return "";
  }
}

function statePill(r: ReminderView) {
  if (r.finished) {
    return <CardPill tone="muted">завершено</CardPill>;
  }
  return r.enabled ? <CardPill tone="ok">включено</CardPill> : <CardPill tone="muted">выключено</CardPill>;
}

const DONE_TITLES: Record<string, string> = {
  reminders_create: "Напоминание создано",
  reminders_update: "Напоминание изменено",
};

function ReminderBody({ reminder, toolName }: { reminder: ReminderView; toolName: string }) {
  const remove = useDeleteReminder();
  // A new reminder is taken back by deleting it; an edit has no previous
  // state to return to.
  const undo = useCardUndo(async () => {
    await remove.mutateAsync({ params: { path: { id: reminder.id } } });
    return { restored: 1, skipped: [] };
  });
  const go = useCardNavigate();
  const host = useHost();
  const list = useRemindersQuery(reminder.spaceId);
  const update = useSetReminderEnabled();
  const [enabled, setEnabled] = useState(reminder.enabled);
  const [busy, setBusy] = useState(false);
  const source: Reminder | undefined = list.data?.find((r) => r.id === reminder.id);
  const next = reminder.nextDueAt ? formatDateTime(reminder.nextDueAt) : "";

  async function toggle() {
    if (!source) {
      return;
    }
    setBusy(true);
    try {
      await update.mutateAsync({ params: { path: { id: reminder.id } }, body: { enabled: !enabled } });
      setEnabled(!enabled);
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось изменить напоминание: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  const blocks: CardBlock[] = [
    {
      key: "text",
      row: (
        <CardRow
          title={reminder.message}
          subtitle={schedule(reminder)}
          pill={statePill({ ...reminder, enabled })}
        />
      ),
    },
  ];
  if (next && enabled) {
    blocks.push({ key: "next", row: <CardRow title="Следующее" qty={next} /> });
  }
  blocks.push({
    key: "repeat",
    row: <CardRow title="Повторять, пока не подтвердите" qty={`каждые ${reminder.repeatMinutes} мин`} />,
  });
  const done = DONE_TITLES[toolName];
  const edit: CardAction = { label: "Изменить", onClick: () => go(REMINDERS) };
  const power: CardAction = {
    label: enabled ? "Отключить" : "Включить",
    onClick: () => void toggle(),
    loading: busy,
    disabled: !source || reminder.finished,
  };
  if (undo.outcome) {
    return (
      <AssistantCard state="done" mark="undone" title="Возвращено, как было" subtitle="Напоминание удалено">
        <CardRow title={reminder.message} subtitle={schedule(reminder)} />
      </AssistantCard>
    );
  }
  return (
    <AssistantCard
      {...(done ? { state: "done" as const } : { state: "info" as const, icon: IconBell })}
      title={done ?? "Напоминание"}
      actions={toolName === "reminders_create" ? [undo.action, edit] : [edit, power]}
    >
      <UndoNotes undo={undo} />
      <CardBody blocks={blocks} />
    </AssistantCard>
  );
}

/** `reminders_create`, `reminders_update`, `reminders_get`. */
export function ReminderCard({ toolName, data }: ToolCardProps) {
  const reminder = toReminder(data);
  if (!reminder) {
    throw new UnreadableResult();
  }
  return <ReminderBody reminder={reminder} toolName={toolName} />;
}

/** `reminders_list`. */
export function ReminderList({ data }: ToolCardProps) {
  const go = useCardNavigate();
  needList(data, "reminders");
  const reminders = parseReminders(data);
  const on = reminders.filter((r) => r.enabled && !r.finished).length;
  const blocks: CardBlock[] = reminders.map((r) => ({
    key: r.id || r.message,
    row: <CardRow title={r.message} subtitle={schedule(r)} pill={statePill(r)} />,
  }));
  return (
    <AssistantCard
      state="info"
      icon={IconBell}
      title="Напоминания"
      subtitle={reminders.length === 0 ? "Напоминаний нет" : `${reminders.length} · ${on} включено`}
      actions={[{ label: "Открыть", onClick: () => go(REMINDERS) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

/** `reminders_complete`, `reminders_delete`. */
export function ActionDone({ toolName, data }: ToolCardProps) {
  const deleted = toolName === "reminders_delete";
  const reminder = toReminder(data);
  if (deleted && data.deleted !== true) {
    throw new UnreadableResult();
  }
  return (
    <AssistantCard state="done" title={deleted ? "Напоминание удалено" : "Отмечено выполненным"}>
      {reminder ? <CardRow title={reminder.message} subtitle={schedule(reminder)} /> : null}
    </AssistantCard>
  );
}
