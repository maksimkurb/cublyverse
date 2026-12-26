import { useEffect, useState } from "react";

import type { Reminder } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useAuth } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { Button, EmptyState, Notice, Segmented, Switch } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconCheck } from "../../ui/icons";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace } from "../workspaces/selection";
import { ReminderEditor } from "./ReminderEditor";
import { useCompleteReminder, useRemindersQuery, useSetReminderEnabled } from "./data";
import { reminderScheduleLine, reminderStatusLine } from "./format";
import { groupReminders, momentLabel, pickHero, shortSchedule } from "./hero";
import { reminderLocalTime } from "./zone";

import "../../ui/rows.css";
import "./reminders.css";

type EditorState = { mode: "create" } | { mode: "edit"; reminder: Reminder } | null;

type Filter = "all" | "recurring" | "once";

const FILTERS: ReadonlyArray<{ value: Filter; label: string }> = [
  { value: "all", label: "Все" },
  { value: "recurring", label: "Повторяющиеся" },
  { value: "once", label: "Один раз" },
];

/** Reminders screen: one main thing in the hero, then every reminder by day. */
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
  const update = useSetReminderEnabled();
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
  // The hero speaks about one reminder. A pending one is not repeated in the
  // list; an upcoming one stays there, where it can be edited and switched.
  const hero = pickHero(reminders);
  const heroPending = hero.pending ? (reminders.find((item) => item.id === hero.reminderId) ?? null) : null;
  const loaded = query.isSuccess;
  const visible =
    filter === "all"
      ? reminders
      : reminders.filter((reminder) =>
          filter === "once" ? reminder.schedule_kind === "once" : reminder.schedule_kind !== "once",
        );
  const list = visible.filter((reminder) => reminder.id !== heroPending?.id);
  // Grouped by the server state: a row only moves once the change is saved.
  const saved = new Set(list.map((reminder) => reminder.id));
  const groups = groupReminders((query.data ?? []).filter((reminder) => saved.has(reminder.id)));
  const byId = new Map(list.map((reminder) => [reminder.id, reminder]));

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
        body: { enabled },
      });
    } catch (cause) {
      setOptimistic((current) => {
        const next = { ...current };
        delete next[reminder.id];
        return next;
      });
      host.haptic("error");
      kubiReact("shake");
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
      kubiReact("jump");
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось отметить напоминание: ${describeApiError(cause)}`);
    } finally {
      setCompleting(null);
    }
  }

  return (
    <div className="page page--reminders">
      <HeroHeader
        title="Напоминания"
        shortTitle={loaded && hero.reminderId ? hero.title : "Напоминания"}
        heroTitle={loaded ? hero.title : undefined}
        heroText={loaded ? hero.text : undefined}
        right={<SpaceButton app="reminders" space={space} />}
        visual={<Kubi app="reminders" mood={hero.mood} fill={hero.fill} label={hero.kubiLabel} />}
        actions={
          heroPending ? (
            <HeroButton loading={completing === heroPending.id} onClick={() => void markDone(heroPending)}>
              <IconCheck aria-hidden="true" />
              Выполнено
            </HeroButton>
          ) : undefined
        }
      >
        <SpaceState app="reminders" space={space} />

        {spaceId && query.isPending && (
          <p className="page__state rem-note" role="status">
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

        {loaded && reminders.length === 0 && (
          <EmptyState title="Нет напоминаний">Добавьте первое напоминание — оно появится здесь как будильник</EmptyState>
        )}

        {reminders.length > 0 && (
          <section aria-label="Напоминания">
            <Segmented label="Фильтр по расписанию" value={filter} options={FILTERS} onChange={setFilter} />

            {list.length === 0 && (
              <p className="page__state rem-note">
                {filter === "all"
                  ? heroPending
                    ? "Других напоминаний нет."
                    : "Список пуст."
                  : "С таким расписанием напоминаний нет."}
              </p>
            )}

            {groups.map((group) => (
              <div key={group.key}>
                <h3 className="kb-group">{group.label}</h3>
                <ul className="kb-rows">
                  {group.items.map((item) => {
                    const reminder = byId.get(item.id) ?? item;
                    const occurrence = reminder.active_occurrence;
                    return (
                      <li
                        className={reminder.enabled ? "kb-row rem-row" : "kb-row rem-row rem-row--off"}
                        key={reminder.id}
                      >
                        <span className="rem-row__time" aria-hidden="true">
                          {reminderLocalTime(reminder)}
                        </span>
                        <div className="rem-row__body">
                          <button
                            type="button"
                            className="kb-row__main"
                            aria-label={`Изменить напоминание: ${reminder.message}`}
                            onClick={() => setEditor({ mode: "edit", reminder })}
                          >
                            <span className="kb-row__title">{reminder.message}</span>
                            <span className="kb-row__sub" aria-hidden="true">
                              {reminder.finished
                                ? "завершено"
                                : occurrence
                                  ? `ждёт отметки с ${momentLabel(occurrence.scheduled_at)}`
                                  : shortSchedule(reminder)}
                            </span>
                            <span className="cv-sr-only">{reminderLocalTime(reminder)}</span>
                            <span className="cv-sr-only">{reminderScheduleLine(reminder)}</span>
                            <span className="cv-sr-only">{reminderStatusLine(reminder)}</span>
                          </button>
                          {occurrence && (
                            <button
                              type="button"
                              className="kb-link"
                              aria-label={`Выполнено: ${reminder.message}`}
                              disabled={completing === reminder.id}
                              onClick={() => void markDone(reminder)}
                            >
                              Выполнено
                            </button>
                          )}
                        </div>
                        <Switch
                          aria-label={`Включить напоминание: ${reminder.message}`}
                          checked={reminder.enabled}
                          disabled={Boolean(toggling[reminder.id]) || reminder.finished}
                          onCheckedChange={(checked) => void toggle(reminder, checked)}
                        />
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </section>
        )}
      </HeroHeader>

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
