import { openSectionTab, SectionTabs, useSectionTab } from "../../ui/SectionTabs";
import { REMINDERS_TABS } from "./tabs";
import { useEffect, useLayoutEffect, useState, type ReactNode } from "react";

import type { Reminder } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useAuth } from "../../auth/AuthProvider";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { setQueryParam, usePageTitle, useQueryParam } from "../../router/router";
import { AddButton, Chips, EmptyState, Notice, Segmented, Skeleton, Switch } from "../../ui/controls";
import { AskField, useRegisterVoiceFab } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconBack, IconCheck } from "../../ui/icons";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { pushToast } from "../../ui/toasts";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace, type CurrentWorkspace } from "../workspaces/selection";
import { useAfterAssistant } from "./afterAssistant";
import { ReminderEditor } from "./ReminderEditor";
import { useCompleteReminder, useCreateReminder, useRemindersQuery, useSetReminderEnabled } from "./data";
import { MAX_MESSAGE_LENGTH, type ReminderFormValues } from "./form";
import { reminderScheduleLine, reminderStatusLine } from "./format";
import { archiveLine, groupReminders, isArchived, momentLabel, pickHero, shortSchedule, sortArchive, whenLabel } from "./hero";
import { parseQuickReminder, quickFormValues, quickMoments, quickPlan } from "./quick";
import { closeList, TodoPanel } from "./TodoPanel";
import { reminderLocalTime } from "./zone";

import "../../ui/rows.css";
import "./reminders.css";

type EditorState = { mode: "create"; draft?: Partial<ReminderFormValues> } | { mode: "edit"; reminder: Reminder } | null;

type Filter = "all" | "recurring" | "once";

/** The chip that leaves the quick choices for the form. */
const OTHER_TIME = "other";

const FILTERS: ReadonlyArray<{ value: Filter; label: string }> = [
  { value: "all", label: "Все" },
  { value: "recurring", label: "Повторяющиеся" },
  { value: "once", label: "Один раз" },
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
  const tab = useSectionTab(REMINDERS_TABS);
  // A tab opens at its top level: out of a list and out of the archive.
  function openTab(next: typeof tab) {
    closeList();
    setQueryParam("view", null, true);
    openSectionTab(REMINDERS_TABS, next);
  }
  const tabs = <SectionTabs tabs={REMINDERS_TABS} value={tab} onChange={openTab} />;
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

  const refetch = query.refetch;
  useAfterAssistant(() => void refetch());

  const [line, setLine] = useState("");
  // What is typed in the bar goes on in the form.
  const openCreate = () => {
    const quick = parseQuickReminder(line);
    setEditor({ mode: "create", draft: quick.at ? quickFormValues(quick.text, quick.at) : { text: quick.text } });
  };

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
      <li className={reminder.enabled && !archived ? "kb-row" : "kb-row kb-row--off rem-row--off"} key={reminder.id}>
        <span className="kb-row__lead kb-row__lead--time rem-row__time" aria-hidden="true">
          {reminderLocalTime(reminder)}
        </span>
        <button
          type="button"
          className="kb-row__main"
          aria-label={`Изменить напоминание: ${reminder.message}`}
          // Saving a past reminder means planning it again.
          onClick={() => setEditor({ mode: "edit", reminder: archived ? { ...reminder, enabled: true } : reminder })}
        >
          <span className="kb-row__title kb-row__title--wrap">{reminder.message}</span>
          <span className="kb-row__sub" aria-hidden="true">
            {archived
              ? archiveLine(reminder)
              : occurrence
                ? `ждёт с ${momentLabel(occurrence.scheduled_at)}`
                : shortSchedule(reminder)}
          </span>
          <span className="cv-sr-only">{reminderLocalTime(reminder)}</span>
          <span className="cv-sr-only">{reminderScheduleLine(reminder)}</span>
          <span className="cv-sr-only">{reminderStatusLine(reminder)}</span>
        </button>
        {/* One action at the right: a waiting reminder is marked here and switched off in the editor. */}
        {archived ? null : occurrence ? (
          <button
            type="button"
            className="kb-link"
            aria-label={`Выполнено: ${reminder.message}`}
            disabled={completing === reminder.id}
            onClick={() => void markDone(reminder)}
          >
            Выполнено
          </button>
        ) : (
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

  const status = (
    <>
      <SpaceState app="reminders" space={space} />

      {spaceId && query.isPending && <Skeleton />}

      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить напоминания: {describeApiError(query.error)}</span>
          <button type="button" className="kb-link" onClick={() => void query.refetch()}>
            Повторить
          </button>
        </Notice>
      )}
    </>
  );
  const spaceButton = <SpaceButton app="reminders" space={space} />;

  return (
    <>
      {archiveOpen ? (
        <ReminderArchive tabs={tabs} right={spaceButton} onBack={closeArchive}>
          <div className="kb-stack">
            {status}
            <p className="cv-field__hint">
              Прошедшие напоминания. Откройте любое и поставьте новую дату, чтобы вернуть его в список.
            </p>
          </div>
          {loaded &&
            (archive.length === 0 ? (
              <EmptyState title="Архив пуст">Здесь появятся прошедшие напоминания.</EmptyState>
            ) : (
              <ul className="kb-rows">{archive.map((reminder) => renderRow(reminder, true))}</ul>
            ))}
        </ReminderArchive>
      ) : (
        <HeroHeader
          key="list"
          above={tabs}
          title="Расписание"
          shortTitle={loaded && hero.reminderId ? hero.title : "Напоминания"}
          heroTitle={loaded ? hero.title : undefined}
          heroText={loaded ? hero.text : undefined}
          right={spaceButton}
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
          <div className="kb-stack">
            {status}

            {spaceId && <AddButton onClick={openCreate}>Новое напоминание</AddButton>}

            {loaded && current.length === 0 && (
              <EmptyState title="Нет напоминаний">Добавьте первое напоминание — оно появится здесь как будильник</EmptyState>
            )}
          </div>

          {current.length > 0 && (
            <section aria-label="Напоминания">
              <Segmented label="Фильтр по расписанию" value={filter} options={FILTERS} onChange={setFilter} />

              {list.length === 0 && (
                <EmptyState
                  title={
                    filter === "all"
                      ? heroPending
                        ? "Других напоминаний нет."
                        : "Список пуст."
                      : "С таким расписанием напоминаний нет."
                  }
                />
              )}

              {groups.map((group) => (
                <div key={group.key}>
                  <h3 className="kb-group">{group.label}</h3>
                  <ul className="kb-rows">{group.items.map((item) => renderRow(byId.get(item.id) ?? item))}</ul>
                </div>
              ))}
            </section>
          )}

          {loaded && archive.length > 0 && (
            <ul className="kb-rows">
              <li className="kb-row kb-row--link">
                <span className="kb-row__lead" aria-hidden="true" />
                <button
                  type="button"
                  className="kb-row__main kb-row__main--stretch"
                  aria-label={`Архив · ${archive.length}`}
                  onClick={() => setQueryParam("view", "archive")}
                >
                  <span className="kb-row__title">Архив</span>
                </button>
                <span className="kb-row__value" aria-hidden="true">
                  {archive.length}
                  <span className="kb-row__chevron" />
                </span>
              </li>
            </ul>
          )}
        </HeroHeader>
      )}

      {spaceId && !archiveOpen && <QuickReminderField spaceId={spaceId} line={line} onLine={setLine} onForm={openCreate} />}

      {editor && (
        <ReminderEditor
          mode={editor.mode}
          draft={editor.mode === "create" ? editor.draft : undefined}
          reminder={editor.mode === "edit" ? editor.reminder : undefined}
          spaceId={spaceId}
          currentUserId={currentUserId}
          onClose={() => setEditor(null)}
          onFinished={() => {
            if (editor.mode === "create") {
              setLine("");
            }
            setEditor(null);
          }}
        />
      )}
    </>
  );
}

/** The bottom bar as a field: a line becomes a reminder without the assistant. */
function QuickReminderField({
  spaceId,
  line,
  onLine,
  onForm,
}: {
  spaceId: string;
  line: string;
  onLine: (line: string) => void;
  onForm: () => void;
}) {
  const host = useHost();
  const create = useCreateReminder();
  const [picked, setPicked] = useState(0);
  const quick = parseQuickReminder(line);
  const moments = quick.at ? [{ label: whenLabel(quick.at), at: quick.at }] : quickMoments();
  const choice = Math.min(picked, moments.length - 1);

  async function submit() {
    if (quick.repeats) {
      onForm();
      return;
    }
    const { at } = moments[choice];
    const result = quickPlan(quick.text, at);
    try {
      if (!result.ok) {
        throw new Error(result.message);
      }
      await create.mutateAsync({ body: { ...result.plan.primary, space_id: spaceId } });
      host.haptic("success");
      kubiReact("nod");
      onLine("");
      setPicked(0);
      pushToast(`Напомню: ${whenLabel(at).toLowerCase()}`);
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось добавить напоминание: ${describeApiError(cause)}`);
    }
  }

  return (
    <AskField
      label="О чём напомнить"
      placeholder="Напомнить…"
      submitLabel={quick.repeats ? "Настроить повтор" : "Добавить напоминание"}
      value={line}
      maxLength={MAX_MESSAGE_LENGTH}
      busy={create.isPending}
      onChange={onLine}
      onSubmit={() => void submit()}
      above={
        line.trim() !== "" && (
          <Chips
            className="rem-when"
            label="Когда напомнить"
            value={quick.repeats ? null : moments[choice].label}
            options={[
              ...(quick.repeats ? [] : moments.map((moment) => ({ value: moment.label, label: moment.label }))),
              { value: OTHER_TIME, label: quick.repeats ? "Настроить повтор…" : "Другое время…" },
            ]}
            onChange={(next) => (next === OTHER_TIME ? onForm() : setPicked(moments.findIndex((moment) => moment.label === next)))}
          />
        )
      }
    />
  );
}

/** The past reminders, a screen of its own; back leaves it. */
function ReminderArchive({
  tabs,
  right,
  onBack,
  children,
}: {
  tabs: ReactNode;
  right: ReactNode;
  onBack: () => void;
  children: ReactNode;
}) {
  const host = useHost();
  useHostBackButton(onBack);
  // It opens from its top, wherever the list was scrolled to.
  useLayoutEffect(() => {
    document.documentElement.scrollTop = 0;
  }, []);
  return (
    <HeroHeader
      key="archive"
      above={tabs}
      title="Архив"
      right={right}
      visual={null}
      back={
        host.isTelegram ? undefined : (
          <button type="button" className="cv-iconbtn kb-back" aria-label="К списку напоминаний" onClick={onBack}>
            <IconBack aria-hidden="true" />
          </button>
        )
      }
    >
      <section aria-label="Архив">{children}</section>
    </HeroHeader>
  );
}
