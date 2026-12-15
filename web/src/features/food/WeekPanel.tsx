import { useEffect, useMemo, useState } from "react";

import type { FoodGenerationJob, FoodMeal, FoodPlanComment, FoodPlanEntry } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, EmptyState, Menu, Notice, Sheet, type MenuItem } from "../../ui/controls";
import { IconEdit } from "../../ui/icons";
import { Lightbox, Photo } from "../../ui/photo";
import { pushToast } from "../../ui/toasts";
import { plural } from "./units";
import {
  asFoodConflict,
  useClearFoodPlanSlot,
  useCreateFoodComment,
  useDeleteFoodComment,
  useCurrentFoodGenerationJob,
  useFoodComments,
  useFoodGenerationJob,
  useFoodPlan,
  useFoodPrefs,
  useGenerateFoodPlan,
  useReopenFoodPlanSlot,
  useSkipFoodPlanSlot,
} from "./data";
import { isFoodStreamConnected, useFoodStream } from "./stream";
import { openRecipe } from "./FoodScreen";
import { GenerationProgress } from "./GenerationProgress";
import { ProposalsSection } from "./Proposals";
import { RecipeView } from "./RecipeView";
import { CookedDialog, MoveDialog, RatingDialog, ReplaceDialog } from "./WeekDialogs";
import { CookScreen } from "./CookScreen";
import {
  addWeeksISO,
  browserTimeZone,
  currentMonday,
  dayHeading,
  dayMonthLabel,
  mealLabel,
  mealsForDay,
  summaryItems,
  unsafeLabel,
  weekdayShort,
  weekDays,
  weekRangeLabel,
  zonedToday,
} from "./week";

/** True while the browser reports a network connection. */
function useOnline(): boolean {
  const [online, setOnline] = useState(() => (typeof navigator === "undefined" ? true : navigator.onLine));
  useEffect(() => {
    const down = () => setOnline(false);
    const up = () => setOnline(true);
    window.addEventListener("offline", down);
    window.addEventListener("online", up);
    return () => {
      window.removeEventListener("offline", down);
      window.removeEventListener("online", up);
    };
  }, []);
  return online;
}

interface SlotTarget {
  day: string;
  slot: FoodMeal;
}

/** Day comments: the thread of one day with an add field; any member may delete any comment. */
function DayComments({ workspaceId, day, comments }: { workspaceId: string; day: string; comments: FoodPlanComment[] }) {
  const host = useHost();
  const create = useCreateFoodComment();
  const remove = useDeleteFoodComment();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const dayComments = comments.filter((comment) => comment.day === day && !comment.slot);

  async function submit() {
    const trimmed = text.trim();
    if (trimmed === "") {
      return;
    }
    setBusy(true);
    try {
      await create.mutateAsync({ params: { path: { id: workspaceId } }, body: { day, text: trimmed } });
      setText("");
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось оставить комментарий: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  async function removeComment(comment: FoodPlanComment) {
    if (!(await host.showConfirm("Удалить комментарий?"))) {
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, cid: comment.id } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить комментарий: ${describeApiError(cause)}`);
    }
  }

  return (
    <section className="page__section" aria-label={`Комментарии: ${dayMonthLabel(day)}`}>
      <h3 className="page__subtitle">Комментарии</h3>
      {dayComments.length > 0 && (
        <ul className="card-list" aria-label="Комментарии дня">
          {dayComments.map((comment) => (
            <li key={comment.id} className="card food-comment">
              <p className="food-comment__text">{comment.text}</p>
              <p className="food-comment__meta">{comment.author.display_name || "Участник"}</p>
              <Button size="s" variant="ghost" aria-label={`Удалить комментарий: ${comment.text}`} onClick={() => void removeComment(comment)}>
                Удалить
              </Button>
            </li>
          ))}
        </ul>
      )}
      <form
        className="food-comment__form"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <label className="cv-field">
          <span className="cv-field__label">Пожелание к дню</span>
          <input
            className="cv-input"
            value={text}
            maxLength={2000}
            placeholder="Например: в пятницу что-нибудь побыстрее"
            onChange={(event) => setText(event.target.value)}
          />
        </label>
        <Button type="submit" size="s" loading={busy} disabled={text.trim() === ""}>
          Отправить
        </Button>
      </form>
    </section>
  );
}

/**
 * «Неделя»: one compact head row (week arrows with the day buttons between
 * them), dish tiles with photos, summary below the dishes and off-schedule
 * entries. Day comments and the week actions live in a fixed bottom-right
 * cluster above the shell voice FAB; the comment button opens its sheet. A
 * tile tap opens the full-screen recipe; the «⋯» menu holds
 * Готовить/Приготовили/Пропустили/Вернуть/Заменить/Перенести/Убрать.
 * Refreshes on window focus; slot marks need a network connection.
 */
export function WeekPanel({
  workspaceId,
  onShownWeekChange,
}: {
  workspaceId: string;
  /** Reports the paged week to the shell, whose voice FAB speaks for it. */
  onShownWeekChange?: (week: string) => void;
}) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();

  const [week, setWeek] = useState<string | null>(null);
  const shownWeek = week ?? currentMonday(timeZone);

  useEffect(() => {
    onShownWeekChange?.(shownWeek);
  }, [shownWeek, onShownWeekChange]);
  const days = useMemo(() => weekDays(shownWeek), [shownWeek]);
  const today = zonedToday(timeZone);
  const [selectedDay, setSelectedDay] = useState<string | null>(null);

  const plan = useFoodPlan(workspaceId, shownWeek);
  const comments = useFoodComments(workspaceId, shownWeek);
  useFoodStream(workspaceId, shownWeek);
  const entries = useMemo(() => plan.data?.entries ?? [], [plan.data]);
  const entryBySlot = useMemo(() => new Map(entries.map((entry) => [`${entry.day}|${entry.slot}`, entry])), [entries]);

  // Days with no scheduled cooking and no entries disappear from the week
  // entirely (e.g. weekends the space turned off); a day with only history
  // (cooked/skipped) or a manual snack stays visible. Degenerate all-off
  // weeks keep the full strip so the screen never goes blank.
  const shownDays = useMemo(() => {
    const visible = days.filter(
      (day) => mealsForDay(prefs.data?.meals.days, day).length > 0 || entries.some((entry) => entry.day === day),
    );
    return visible.length > 0 ? visible : days;
  }, [days, prefs.data, entries]);
  const shownDay =
    selectedDay !== null && shownDays.includes(selectedDay)
      ? selectedDay
      : shownDays.includes(today)
        ? today
        : shownDays[0];

  const meals = useMemo<ReadonlyArray<FoodMeal>>(
    () => mealsForDay(prefs.data?.meals.days, shownDay),
    [prefs.data, shownDay],
  );
  const snackEntry = entryBySlot.get(`${shownDay}|snack`);
  const dayHasEntries = entries.some((entry) => entry.day === shownDay);
  const dayOff = meals.length === 0 && !dayHasEntries;

  const offSchedule = useMemo(() => entries.filter((entry) => entry.off_schedule), [entries]);
  const slotComments = useMemo(() => (comments.data?.items ?? []).filter((comment) => comment.slot), [comments.data]);

  const generate = useGenerateFoodPlan();
  const [generateMode, setGenerateMode] = useState<"empty" | "all" | null>(null);
  const [activeJobId, setActiveJobId] = useState<string | null>(null);
  const [trackedJob, setTrackedJob] = useState<FoodGenerationJob | null>(null);
  // Highest progress shown for the running job: polls and the two job
  // sources (POST response, polled job, resumed current job) can momentarily
  // disagree, and the bar must never jump backwards or blink to the floor.
  const [shownProgress, setShownProgress] = useState<number | null>(null);
  const currentJob = useCurrentFoodGenerationJob(workspaceId, activeJobId ? null : shownWeek);
  const jobQuery = useFoodGenerationJob(workspaceId, activeJobId);

  // Reopen mid-job: resume polling from the week's latest running job.
  useEffect(() => {
    const job = currentJob.data;
    if (job && job.status === "running" && job.week === shownWeek && !activeJobId) {
      setActiveJobId(job.job_id);
      setTrackedJob(job);
      setGenerateMode(job.mode);
      setShownProgress((prev) => Math.max(prev ?? 0, job.progress));
    }
  }, [currentJob.data, shownWeek, activeJobId]);

  // Job lifecycle: running updates the tracked stage; done refreshes the
  // week and toasts; error is shown to the user.
  useEffect(() => {
    const job = jobQuery.data;
    if (!job || job.job_id !== activeJobId) {
      return;
    }
    if (job.status === "running") {
      setTrackedJob(job);
      setShownProgress((prev) => Math.max(prev ?? 0, job.progress));
      return;
    }
    setActiveJobId(null);
    setTrackedJob(null);
    setGenerateMode(null);
    setShownProgress(null);
    if (job.status === "done") {
      pushToast(job.agent_used ? "Готово: неделя собрана (ИИ-планировщик участвовал)." : "Готово: неделя собрана.");
      host.haptic("success");
      void plan.refetch();
      void comments.refetch();
    } else {
      host.haptic("error");
      void host.showAlert(job.error ?? "Не удалось собрать неделю.");
    }
    // plan/comments/host are stable enough for this one-shot transition.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jobQuery.data, activeJobId]);
  const skipSlot = useSkipFoodPlanSlot();
  const reopenSlot = useReopenFoodPlanSlot();
  const clearSlot = useClearFoodPlanSlot();

  const [replacing, setReplacing] = useState<SlotTarget | null>(null);
  const [cooking, setCooking] = useState<FoodPlanEntry | null>(null);
  const [cookMode, setCookMode] = useState<FoodPlanEntry | null>(null);
  const [rating, setRating] = useState<FoodPlanEntry | null>(null);
  const [moving, setMoving] = useState<FoodPlanEntry | null>(null);
  const [commentsOpen, setCommentsOpen] = useState(false);
  const [zoom, setZoom] = useState<{ url: string; title: string } | null>(null);
  const [viewing, setViewing] = useState<{ recipeId: string; choose: ((recipeId: string) => void) | null } | null>(null);

  // Live updates replace the focus refresh while the stream of the shown
  // week is connected; when it is down, focus refetches as before.
  useEffect(() => {
    function onFocus() {
      if (isFoodStreamConnected(workspaceId, shownWeek)) {
        return;
      }
      void plan.refetch();
      void comments.refetch();
      void prefs.refetch();
    }
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  });

  function closeDialogs() {
    setReplacing(null);
    setCooking(null);
    setCookMode(null);
    setRating(null);
    setMoving(null);
    setViewing(null);
    void plan.refetch();
    void comments.refetch();
  }

  function conflictMessage(cause: unknown): string | null {
    const conflict = asFoodConflict(cause);
    if (conflict?.code === "plan_changed") {
      return "План изменился: неделя обновлена.";
    }
    return null;
  }

  async function handleGenerate(mode: "empty" | "all", balance: "fiber" | "protein" | "light" | null = null) {
    if (generateMode !== null || generate.isPending || trackedJob?.status === "running") {
      return;
    }
    const confirmTitle =
      balance === "fiber"
        ? "Собрать заново с упором на клетчатку"
        : balance === "protein"
          ? "Собрать заново с упором на белок"
          : balance === "light"
            ? "Лёгкую неделю заново"
            : "Собрать заново";
    if (
      mode === "all" &&
      !(await host.showConfirm(`«${confirmTitle}» заменит все запланированные блюда недели с сегодняшнего дня. Продолжить?`))
    ) {
      return;
    }
    setGenerateMode(mode);
    setShownProgress(null);
    try {
      const job = await generate.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { week: shownWeek, mode, ...(balance ? { balance } : {}) },
      });
      if (job && typeof job === "object" && "status" in job && job.status === "running") {
        setTrackedJob(job);
        setActiveJobId(job.job_id);
        setShownProgress(job.progress ?? 0);
        return;
      }
      // A finished response (or a job that already completed): refresh now.
      const entries = (job as unknown as { entries?: unknown[] }).entries;
      const count = entries ? entries.length : null;
      pushToast(count !== null ? `Готово: ${count} ${plural(count, ["блюдо", "блюда", "блюд"])}.` : "Готово: неделя собрана.");
      host.haptic("success");
      setGenerateMode(null);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(conflictMessage(cause) ?? `Не удалось собрать неделю: ${describeApiError(cause)}`);
      setGenerateMode(null);
    }
  }

  async function handleMark(entry: FoodPlanEntry, mark: "skip" | "reopen") {
    try {
      const mutate = mark === "skip" ? skipSlot.mutateAsync : reopenSlot.mutateAsync;
      await mutate({ params: { path: { id: workspaceId, day: entry.day, slot: entry.slot } }, body: { version: entry.version } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(conflictMessage(cause) ?? `Не удалось отметить слот: ${describeApiError(cause)}`);
    }
  }

  async function handleClear(entry: FoodPlanEntry) {
    if (!(await host.showConfirm(`Убрать «${entry.title}» из плана?`))) {
      return;
    }
    try {
      await clearSlot.mutateAsync({
        params: { path: { id: workspaceId, day: entry.day, slot: entry.slot }, query: { version: entry.version } },
      });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(conflictMessage(cause) ?? `Не удалось убрать блюдо: ${describeApiError(cause)}`);
    }
  }

  function statusBadge(entry: FoodPlanEntry): string | null {
    if (entry.status === "cooked") {
      return "Приготовлено";
    }
    if (entry.status === "skipped") {
      return "Пропущено";
    }
    if (entry.cook_mode === "leftover") {
      return "Остатки";
    }
    return null;
  }

  function tileSub(entry: FoodPlanEntry): string | null {
    const badge = statusBadge(entry);
    if (badge) {
      return badge;
    }
    if (entry.unsafe_for.length > 0) {
      return unsafeLabel(entry.unsafe_for.map((member) => member.display_name));
    }
    return entry.warning ?? null;
  }

  function menuItems(entry: FoodPlanEntry): MenuItem[] {
    const markDisabled = !online;
    if (entry.status === "cooked" || entry.status === "skipped") {
      const items: MenuItem[] = [{ label: "Вернуть", disabled: markDisabled, onSelect: () => void handleMark(entry, "reopen") }];
      if (entry.status === "skipped") {
        items.push({ label: "Перенести…", onSelect: () => setMoving(entry) });
      }
      items.push({ label: "Убрать", danger: true, onSelect: () => void handleClear(entry) });
      return items;
    }
    const items: MenuItem[] = [
      { label: "Приготовили", disabled: markDisabled, onSelect: () => setCooking(entry) },
    ];
    if (entry.recipe_id) {
      items.push({ label: "Готовить", onSelect: () => setCookMode(entry) });
    }
    items.push(
      { label: "Заменить", onSelect: () => setReplacing({ day: entry.day, slot: entry.slot }) },
      { label: "Пропустили", disabled: markDisabled, onSelect: () => void handleMark(entry, "skip") },
      { label: "Убрать", danger: true, onSelect: () => void handleClear(entry) },
    );
    return items;
  }

  function openEntry(entry: FoodPlanEntry) {
    if (entry.recipe_id) {
      openRecipe(entry.recipe_id, entry.day, entry.slot);
    } else {
      setReplacing({ day: entry.day, slot: entry.slot });
    }
  }

  function renderTile(entry: FoodPlanEntry, meal: string, showDay: boolean) {
    const sub = tileSub(entry);
    const title = `${meal}${showDay ? `, ${dayMonthLabel(entry.day)}` : ""}: ${entry.title}`;
    return (
      <div className="food-tile">
        <span className="food-tile__thumb">
          <Photo
            url={entry.photo}
            alt={entry.title}
            onOpen={entry.photo ? () => setZoom({ url: entry.photo as string, title: entry.title }) : undefined}
          />
        </span>
        <button type="button" className="food-tile__body" aria-label={`Открыть рецепт: ${title}`} onClick={() => openEntry(entry)}>
          <span className="food-tile__title">{entry.title}</span>
          {sub && <span className="food-tile__sub">{sub}</span>}
          {!sub && (
            <span className="food-tile__sub">
              {mealLabel(entry.slot)}
              {showDay ? ` · ${dayMonthLabel(entry.day)}` : ""}
            </span>
          )}
        </button>
        <Menu label={`Действия: ${entry.title}`} items={menuItems(entry)} />
      </div>
    );
  }

  function renderSlot(day: string, slot: FoodMeal, entry: FoodPlanEntry | undefined, showDay: boolean) {
    const dayComments = slotComments.filter((comment) => comment.day === day && comment.slot === slot);
    if (!entry) {
      return (
        <li key={`${day}|${slot}`} className="card food-slot food-slot--empty">
          <div className="food-tile">
            <button
              type="button"
              className="food-tile__body"
              aria-label={`Подобрать: ${mealLabel(slot)}${showDay ? `, ${dayMonthLabel(day)}` : ""}`}
              onClick={() => setReplacing({ day, slot })}
            >
              <span className="food-tile__title">{mealLabel(slot)}</span>
              <span className="food-tile__sub">Пусто — подобрать</span>
            </button>
          </div>
        </li>
      );
    }
    return (
      <li key={`${day}|${slot}`} className="card food-slot">
        {renderTile(entry, mealLabel(slot), showDay)}
        {dayComments.length > 0 && (
          <ul className="food-slot__comments" aria-label="Комментарии к слоту">
            {dayComments.map((comment) => (
              <li key={comment.id} className="food-comment food-comment--slot">
                <p className="food-comment__text">{comment.text}</p>
                <p className="food-comment__meta">{comment.author.display_name || "Участник"}</p>
              </li>
            ))}
          </ul>
        )}
      </li>
    );
  }

  const weekIsCurrent = shownWeek === currentMonday(timeZone);
  const liveJob = jobQuery.data?.status === "running" ? jobQuery.data : trackedJob?.status === "running" ? trackedJob : null;
  const generatingMode = liveJob?.mode ?? generateMode ?? (generate.isPending ? entries.length > 0 ? "all" : "empty" : null);
  const generating = generatingMode !== null || liveJob !== null;
  const generationLabel = liveJob?.stage ? liveJob.stage : generatingMode === "all" ? "Переделываем неделю…" : "Собираем неделю…";
  const generationProgress = liveJob
    ? (shownProgress ?? liveJob.progress)
    : generating
      ? (shownProgress ?? 0.05)
      : null;

  function weekActionItems(): MenuItem[] {
    const hasEntries = entries.length > 0;
    const mode = hasEntries ? "all" : "empty";
    return [
      ...(!weekIsCurrent
        ? [
            {
              label: "Сегодня",
              onSelect: () => {
                setWeek(null);
                setSelectedDay(null);
              },
            } satisfies MenuItem,
          ]
        : []),
      {
        label: hasEntries ? "Собрать заново" : "Собрать неделю",
        disabled: generating,
        onSelect: () => void handleGenerate(mode),
      },
      {
        label: hasEntries ? "Заново с упором на клетчатку" : "Неделя с упором на клетчатку",
        disabled: generating,
        onSelect: () => void handleGenerate(mode, "fiber"),
      },
      {
        label: hasEntries ? "Заново с упором на белок" : "Неделя с упором на белок",
        disabled: generating,
        onSelect: () => void handleGenerate(mode, "protein"),
      },
      {
        label: hasEntries ? "Лёгкую неделю заново" : "Лёгкая неделя",
        disabled: generating,
        onSelect: () => void handleGenerate(mode, "light"),
      },
    ];
  }

  return (
    <div className="food-week">
      <div className="food-week__head">
        <div className="food-week__pager" role="group" aria-label={`Неделя: ${weekRangeLabel(shownWeek)}`}>
          <button
            type="button"
            className="cv-iconbtn"
            aria-label="Предыдущая неделя"
            onClick={() => {
              setWeek(addWeeksISO(shownWeek, -1));
              setSelectedDay(null);
            }}
          >
            <span aria-hidden="true">←</span>
          </button>
          {plan.isSuccess && (
            <div className="food-days" role="group" aria-label="Дни недели">
              {shownDays.map((day) => {
                const count = entries.filter((entry) => entry.day === day).length;
                return (
                  <button
                    key={day}
                    type="button"
                    className="food-day"
                    aria-pressed={day === shownDay}
                    aria-label={`${dayHeading(day)}${count > 0 ? `, блюд: ${count}` : ""}`}
                    onClick={() => setSelectedDay(day)}
                  >
                    <span className="food-day__weekday" aria-hidden="true">
                      {weekdayShort(day)}
                    </span>
                    <span className="food-day__num" aria-hidden="true">
                      {day.slice(8)}
                    </span>
                    {count > 0 && <span className="food-day__dot" aria-hidden="true" />}
                  </button>
                );
              })}
            </div>
          )}
          <button
            type="button"
            className="cv-iconbtn"
            aria-label="Следующая неделя"
            onClick={() => {
              setWeek(addWeeksISO(shownWeek, 1));
              setSelectedDay(null);
            }}
          >
            <span aria-hidden="true">→</span>
          </button>
        </div>
      </div>

      {generating && (
        <div className="food-week__generation">
          <GenerationProgress label={generationLabel} progress={generationProgress} />
        </div>
      )}

      <ProposalsSection workspaceId={workspaceId} />

      {plan.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {plan.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить неделю: {plan.error?.message ?? "неизвестная ошибка"}</span>
          <Button size="s" onClick={() => void plan.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}

      {plan.isSuccess && entries.length === 0 && (
        <EmptyState title="Неделя пустая">
          Нажмите «Собрать неделю» в меню «⋯» — подбор учтёт посуду, аллергии и время.
        </EmptyState>
      )}

      {plan.isSuccess && (
        <>
          <section aria-label={dayHeading(shownDay)}>
            {!online && <p className="page__state">Отметки слота без сети недоступны: нужна сеть.</p>}
            {dayOff ? (
              <p className="food-day__off">В этот день готовки нет</p>
            ) : (
              <ul className="card-list" aria-label="Приёмы пищи">
                {meals.map((slot) => renderSlot(shownDay, slot, entryBySlot.get(`${shownDay}|${slot}`), false))}
                {snackEntry && renderSlot(shownDay, "snack", snackEntry, false)}
              </ul>
            )}
            {!snackEntry && (
              <button
                type="button"
                className="food-snackrow"
                aria-label={`Перекус: ${dayMonthLabel(shownDay)}`}
                onClick={() => setReplacing({ day: shownDay, slot: "snack" })}
              >
                <span className="food-snackrow__icon" aria-hidden="true">
                  +
                </span>
                <span>Перекус</span>
              </button>
            )}
          </section>

          {plan.data && entries.length > 0 && (
            <details className="card food-summary food-summary--inline">
              <summary className="food-summary__label">Баланс недели</summary>
              <ul className="food-summary__list">
                {summaryItems(plan.data.summary).map((item) => (
                  <li key={item.label} className="food-summary__item">
                    <span className="food-summary__label">{item.label}</span>
                    <span className="food-summary__value">{item.text}</span>
                  </li>
                ))}
              </ul>
            </details>
          )}

          {offSchedule.length > 0 && (
            <section aria-label="Вне расписания">
              <h2 className="page__subtitle">Вне расписания</h2>
              <ul className="card-list" aria-label="Блюда вне расписания">
                {offSchedule.map((entry) => renderSlot(entry.day, entry.slot, entry, true))}
              </ul>
            </section>
          )}

          <div className="food-cluster">
            <Menu label="Действия недели" items={weekActionItems()} triggerClassName="food-cluster__menu-btn" />
            <button
              type="button"
              className="food-cluster__btn"
              aria-label="Комментарий к дню"
              onClick={() => setCommentsOpen(true)}
            >
              <IconEdit size={20} aria-hidden="true" />
            </button>
          </div>

          {commentsOpen && (
            <Sheet title={dayHeading(shownDay)} onClose={() => setCommentsOpen(false)}>
              <DayComments workspaceId={workspaceId} day={shownDay} comments={comments.data?.items ?? []} />
            </Sheet>
          )}
        </>
      )}

      {replacing && (
        <ReplaceDialog
          workspaceId={workspaceId}
          day={replacing.day}
          slot={replacing.slot}
          entry={entryBySlot.get(`${replacing.day}|${replacing.slot}`)}
          onClose={closeDialogs}
          onOpenRecipe={(recipeId, choose) => setViewing({ recipeId, choose })}
        />
      )}
      {cooking && <CookedDialog workspaceId={workspaceId} entry={cooking} onClose={closeDialogs} onCooked={(done) => {
        setCooking(null);
        if (done.recipe_id) {
          setRating(done);
        }
        void plan.refetch();
      }} />}
      {rating && rating.recipe_id && (
        <RatingDialog workspaceId={workspaceId} recipeId={rating.recipe_id} title={rating.title} onClose={closeDialogs} />
      )}
      {moving && <MoveDialog workspaceId={workspaceId} entry={moving} week={shownWeek} onClose={closeDialogs} />}
      {cookMode?.recipe_id && (
        <CookScreen workspaceId={workspaceId} recipeId={cookMode.recipe_id} entry={cookMode} onClose={() => setCookMode(null)} />
      )}
      {viewing && (
        <RecipeView
          workspaceId={workspaceId}
          recipeId={viewing.recipeId}
          chooseLabel="Поставить в слот"
          onChoose={(chosen) => {
            const choose = viewing.choose;
            setViewing(null);
            if (choose) {
              choose(chosen);
            }
          }}
          onClose={() => setViewing(null)}
        />
      )}
      {zoom && <Lightbox url={zoom.url} alt={zoom.title} onClose={() => setZoom(null)} />}
    </div>
  );
}
