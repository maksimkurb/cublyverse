import { useEffect, useState } from "react";

import type { Reminder } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useAuth } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { Button, EmptyState, Notice, Segmented, Switch } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { IconCheck } from "../../ui/icons";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace } from "../workspaces/selection";
import { ReminderEditor } from "./ReminderEditor";
import { toggleBody, useCompleteReminder, useRemindersQuery, useUpdateReminder } from "./data";
import { weekdayOptions } from "./form";
import { reminderScheduleLine, reminderStatusLine, scheduleChipLabel } from "./format";

type EditorState = { mode: "create" } | { mode: "edit"; reminder: Reminder } | null;

type Filter = "all" | "recurring" | "once";

const FILTERS: ReadonlyArray<{ value: Filter; label: string }> = [
  { value: "all", label: "Все" },
  { value: "recurring", label: "Повторяющиеся" },
  { value: "once", label: "Один раз" },
];

/** The days of a reminder as chips: weekday squares, month days or a short kind label. */
function ScheduleChips({ reminder }: { reminder: Reminder }) {
  if (reminder.schedule_kind === "monthly" && (reminder.month_week_position === null || reminder.month_week_position === undefined)) {
    return (
      <span className="day-chips" aria-hidden="true">
        {reminder.schedule_days.map((day) => (
          <span className="day-chip day-chip--month" key={day}>
            {day}
          </span>
        ))}
        <span className="day-chips__suffix">числа</span>
      </span>
    );
  }
  if (reminder.schedule_kind === "weekly") {
    return (
      <span className="day-chips" aria-hidden="true">
        {weekdayOptions.map(({ day, label }) => (
          <span className={reminder.schedule_days.includes(day) ? "day-chip day-chip--on" : "day-chip"} key={day}>
            {label.slice(0, 1)}
          </span>
        ))}
      </span>
    );
  }
  return (
    <span className="day-chips" aria-hidden="true">
      <span className="day-chip day-chip--month">{scheduleChipLabel(reminder)}</span>
    </span>
  );
}

/** Reminders screen: what waits for a confirmation, then every reminder. */
export default function RemindersScreen() {
  const host = useHost();
  const { user } = useAuth();
  usePageTitle("Напоминания");

  const space = useCurrentWorkspace("reminders");
  const spaceId = space.current?.id ?? "";
  const voiceAvailable = useAnyVoiceAvailable();
  useRegisterVoiceFab(
    spaceId ? { workspaceId: spaceId, screen: "reminders", week: "", available: voiceAvailable } : null,
  );
  const query = useRemindersQuery(spaceId);
  const update = useUpdateReminder();
  const complete = useCompleteReminder();

  const [editor, setEditor] = useState<EditorState>(null);
  const [filter, setFilter] = useState<Filter>("all");
  const [optimistic, setOptimistic] = useState<Record<string, boolean>>({});
  const [toggling, setToggling] = useState<Record<string, boolean>>({});
  const [completing, setCompleting] = useState<string | null>(null);

  // Drop an optimistic flag once the refetched list agrees with it.
  useEffect(() => {
    const data = query.data;
    if (!data) {
      return;
    }
    setOptimistic((current) => {
      const next = { ...current };
      let changed = false;
      for (const [id, enabled] of Object.entries(current)) {
        const reminder = data.find((item) => item.id === id);
        if (reminder && reminder.enabled === enabled) {
          delete next[id];
          changed = true;
        }
      }
      return changed ? next : current;
    });
  }, [query.data]);

  const reminders = (query.data ?? []).map((reminder) =>
    optimistic[reminder.id] === undefined ? reminder : { ...reminder, enabled: optimistic[reminder.id] },
  );
  const pending = reminders.filter((reminder) => reminder.active_occurrence);
  // One hero for what waits for a confirmation; the rest stay in the list
  // (with their pending status) rather than repeating the same hero.
  const hero = pending[0] ?? null;
  const visible =
    filter === "all"
      ? reminders
      : reminders.filter((reminder) =>
          filter === "once" ? reminder.schedule_kind === "once" : reminder.schedule_kind !== "once",
        );
  const list = visible.filter((reminder) => reminder.id !== hero?.id);

  const openCreate = () => setEditor({ mode: "create" });
  useFabAction(spaceId ? "Новое напоминание" : null, openCreate);

  async function toggle(reminder: Reminder, enabled: boolean) {
    if (toggling[reminder.id]) {
      return;
    }
    host.haptic("selection");
    setOptimistic((current) => ({ ...current, [reminder.id]: enabled }));
    setToggling((current) => ({ ...current, [reminder.id]: true }));
    try {
      await update.mutateAsync({
        params: { path: { id: reminder.id } },
        body: toggleBody(reminder, enabled),
      });
    } catch (cause) {
      setOptimistic((current) => {
        const next = { ...current };
        delete next[reminder.id];
        return next;
      });
      host.haptic("error");
      await host.showAlert(`Не удалось изменить напоминание: ${describeApiError(cause)}`);
    } finally {
      setToggling((current) => {
        const next = { ...current };
        delete next[reminder.id];
        return next;
      });
    }
  }

  async function markDone(reminder: Reminder) {
    setCompleting(reminder.id);
    try {
      await complete.mutateAsync({ params: { path: { id: reminder.id } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отметить напоминание: ${describeApiError(cause)}`);
    } finally {
      setCompleting(null);
    }
  }

  return (
    <div className="page page--reminders">
      <header className="page__head page__head--app page__head--bar">
        <div className="page__head-title">
          <span className="page__head-mark" aria-hidden="true" />
          <h1 className="page__title">Напоминания</h1>
        </div>
        <SpaceButton app="reminders" space={space} />
      </header>

      <SpaceState app="reminders" space={space} />

      {hero && (
        <section className="pending pending--hero" key={hero.id} aria-label={`Ждёт отметки: ${hero.message}`}>
          <div className="pending__meta">
            <span className="cv-eyebrow">Ждёт отметки</span>
            <span className="cv-mono pending__time">{hero.time}</span>
          </div>
          <p className="pending__title">{hero.message}</p>
          <p className="pending__text">Бот напоминает в чате, пока не отметишь.</p>
          <div className="pending__actions">
            <Button variant="solid" loading={completing === hero.id} onClick={() => void markDone(hero)}>
              <IconCheck className="pending__check" />
              Выполнено
            </Button>
            <ScheduleChips reminder={hero} />
          </div>
        </section>
      )}

      {spaceId && query.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}

      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить напоминания: {describeApiError(query.error)}</span>
          <Button size="s" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}

      {query.isSuccess && reminders.length === 0 && (
        <EmptyState title="Нет напоминаний">Добавьте первое напоминание — оно появится здесь как будильник</EmptyState>
      )}

      {reminders.length > 0 && (
        <section className="bento bento--reminders" aria-label="Напоминания">
          <div className="bento__full">
            <Segmented label="Фильтр по расписанию" value={filter} options={FILTERS} onChange={setFilter} />
          </div>

          {list.length === 0 && (
            <p className="page__state bento__full">
              {filter === "all"
                ? hero
                  ? "Других напоминаний нет."
                  : "Список пуст."
                : "С таким расписанием напоминаний нет."}
            </p>
          )}

          <ul className="card-list bento__full">
            {list.map((reminder) => (
              <li className={reminder.enabled ? "card reminder" : "card reminder reminder--off"} key={reminder.id}>
                <button
                  type="button"
                  className="reminder__main"
                  aria-label={`Изменить напоминание: ${reminder.message}`}
                  onClick={() => setEditor({ mode: "edit", reminder })}
                >
                  <span className="reminder__title">{reminder.message}</span>
                  <span className="reminder__row">
                    <ScheduleChips reminder={reminder} />
                    <span className="cv-mono reminder__time">{reminder.time}</span>
                  </span>
                  <span className="cv-sr-only">{reminderScheduleLine(reminder)}</span>
                  <span className={reminder.active_occurrence ? "reminder__status reminder__status--pending" : "reminder__status"}>
                    {reminderStatusLine(reminder)}
                  </span>
                </button>
                <label className="reminder__switch">
                  <Switch
                    aria-label={`Включить напоминание: ${reminder.message}`}
                    checked={reminder.enabled}
                    disabled={Boolean(toggling[reminder.id]) || reminder.finished}
                    onCheckedChange={(checked) => void toggle(reminder, checked)}
                  />
                </label>
              </li>
            ))}
          </ul>
        </section>
      )}

      {editor && (
        <ReminderEditor
          mode={editor.mode}
          reminder={editor.mode === "edit" ? editor.reminder : undefined}
          spaceId={spaceId}
          currentUserId={user.id}
          onClose={() => setEditor(null)}
          onFinished={() => setEditor(null)}
        />
      )}
    </div>
  );
}
