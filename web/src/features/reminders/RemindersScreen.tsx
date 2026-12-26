import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import type { Reminder } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useAuth } from "../../auth/AuthProvider";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { setQueryParam, usePageTitle, useQueryParam } from "../../router/router";
import { Button, EmptyState, Notice, Segmented, Switch } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconBack, IconCheck } from "../../ui/icons";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace, type CurrentWorkspace } from "../workspaces/selection";
import { ReminderEditor } from "./ReminderEditor";
import { useCompleteReminder, useRemindersQuery, useSetReminderEnabled } from "./data";
import { reminderScheduleLine, reminderStatusLine } from "./format";
import { archiveLine, groupReminders, isArchived, momentLabel, pickHero, shortSchedule, sortArchive } from "./hero";
import { TodoPanel } from "./TodoPanel";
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

type Tab = "reminders" | "lists";

const TABS: ReadonlyArray<{ value: Tab; label: string }> = [
  { value: "reminders", label: "Напоминания" },
  { value: "lists", label: "Списки дел" },
];

/** The section has two tabs: reminders of a space and personal to-do lists. */
export default function RemindersScreen() {
  const { user } = useAuth();
  usePageTitle("Напоминания");
  const space = useCurrentWorkspace("reminders");
  const spaceId = space.current?.id ?? "";
  const voiceAvailable = useAnyVoiceAvailable();
  useRegisterVoiceFab(
    spaceId ? { workspaceId: spaceId, screen: "reminders", week: "", available: voiceAvailable } : null,
  );
  const tab: Tab = useQueryParam("tab") === "lists" ? "lists" : "reminders";
  const tabs = (
    <Segmented
      label="Раздел"
      value={tab}
      options={TABS}
      onChange={(next) => setQueryParam("tab", next === "lists" ? next : null, true)}
    />
  );
  return (
    <div className="page page--reminders">
      {tab === "lists" ? (
        <TodoPanel tabs={tabs} currentUserId={user.id} />
      ) : (
        <RemindersPanel tabs={tabs} space={space} currentUserId={user.id} />
      )}
    </div>
  );
}

/** Reminders: one main thing in the hero, then every reminder by day. */
function RemindersPanel({ tabs, space, currentUserId }: { tabs: ReactNode; space: CurrentWorkspace; currentUserId: string }) {
  const host = useHost();
  const spaceId = space.current?.id ?? "";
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
  // What can never fire again is out of the way: «Архив» at the bottom opens it.
  const archivedIds = new Set((query.data ?? []).filter((reminder) => isArchived(reminder)).map((item) => item.id));
  const current = reminders.filter((reminder) => !archivedIds.has(reminder.id));
  const archive = sortArchive(reminders.filter((reminder) => archivedIds.has(reminder.id)));
  const archiveOpen = useQueryParam("view") === "archive";
  const sheetRef = useRef<HTMLDivElement>(null);
  const wasOpen = useRef(archiveOpen);
  useLayoutEffect(() => {
    if (wasOpen.current !== archiveOpen) {
      wasOpen.current = archiveOpen;
      if (archiveOpen && (sheetRef.current?.getBoundingClientRect().top ?? 0) < 0) {
        sheetRef.current?.scrollIntoView?.({ block: "start" });
      }
    }
  }, [archiveOpen]);

  // The hero speaks about one reminder. A pending one is not repeated in the
  // list; an upcoming one stays there, where it can be edited and switched.
  const hero = pickHero(current);
  const heroPending = hero.pending ? (current.find((item) => item.id === hero.reminderId) ?? null) : null;
  const loaded = query.isSuccess;
  const visible =
    filter === "all"
      ? current
      : current.filter((reminder) =>
          filter === "once" ? reminder.schedule_kind === "once" : reminder.schedule_kind !== "once",
        );
  const list = visible.filter((reminder) => reminder.id !== heroPending?.id);
  // Grouped by the server state: a row only moves once the change is saved.
  const saved = new Set(list.map((reminder) => reminder.id));
  const groups = groupReminders((query.data ?? []).filter((reminder) => saved.has(reminder.id)));
  const byId = new Map(list.map((reminder) => [reminder.id, reminder]));

  function closeArchive() {
    setQueryParam("view", null, true);
  }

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

  function renderRow(reminder: Reminder, archived = false) {
    const occurrence = reminder.active_occurrence;
    return (
      <li
        className={reminder.enabled && !archived ? "kb-row rem-row" : "kb-row rem-row rem-row--off"}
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
            // Saving a past reminder means planning it again.
          onClick={() => setEditor({ mode: "edit", reminder: archived ? { ...reminder, enabled: true } : reminder })}
          >
            <span className="kb-row__title">{reminder.message}</span>
            <span className="kb-row__sub" aria-hidden="true">
              {archived
                ? archiveLine(reminder)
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
        {!archived && (
          <Switch
            aria-label={`Включить напоминание: ${reminder.message}`}
            checked={reminder.enabled}
            disabled={Boolean(toggling[reminder.id])}
            onCheckedChange={(checked) => void toggle(reminder, checked)}
          />
        )}
      </li>
    );
  }

  return (
    <>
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
        <div ref={sheetRef} className="rem-top" />
        {!archiveOpen && tabs}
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

        {loaded && !archiveOpen && current.length === 0 && (
          <EmptyState title="Нет напоминаний">Добавьте первое напоминание — оно появится здесь как будильник</EmptyState>
        )}

        {loaded && archiveOpen && (
          <ReminderArchive onBack={closeArchive}>
            {archive.length === 0 ? (
              <p className="page__state rem-note">Здесь появятся прошедшие напоминания.</p>
            ) : (
              <ul className="kb-rows">{archive.map((reminder) => renderRow(reminder, true))}</ul>
            )}
          </ReminderArchive>
        )}

        {!archiveOpen && current.length > 0 && (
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
                  {group.items.map((item) => renderRow(byId.get(item.id) ?? item))}
                </ul>
              </div>
            ))}
          </section>
        )}

        {loaded && !archiveOpen && archive.length > 0 && (
          <button type="button" className="kb-link rem-archive" onClick={() => setQueryParam("view", "archive")}>
            Архив · {archive.length}
          </button>
        )}
      </HeroHeader>

      {editor && (
        <ReminderEditor
          mode={editor.mode}
          reminder={editor.mode === "edit" ? editor.reminder : undefined}
          spaceId={spaceId}
          currentUserId={currentUserId}
          onClose={() => setEditor(null)}
          onFinished={() => setEditor(null)}
        />
      )}
    </>
  );
}

/** The list of past reminders; the messenger back button leaves it. */
function ReminderArchive({ onBack, children }: { onBack: () => void; children: ReactNode }) {
  useHostBackButton(onBack);
  return (
    <section aria-label="Архив">
      <div className="rem-archive__head">
        <button type="button" className="cv-iconbtn" aria-label="К списку напоминаний" onClick={onBack}>
          <IconBack aria-hidden="true" />
        </button>
        <h3>Архив</h3>
      </div>
      <p className="rem-archive__note">Прошедшие напоминания. Откройте любое и поставьте новую дату, чтобы вернуть его в список.</p>
      {children}
    </section>
  );
}
