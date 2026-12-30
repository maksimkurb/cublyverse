import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type { FoodGenerationJob, FoodMeal, FoodPlanEntry, FoodPlanSummary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { AddButton, Button, Chips, EmptyState, Menu, Notice, Segmented, Sheet, Skeleton, type MenuItem } from "../../ui/controls";
import { IconBack, IconCalendar, IconCheck, IconClose, IconDice, IconPlus, IconSwap, IconTrash, IconUtensils } from "../../ui/icons";
import { HeroButton } from "../../ui/HeroHeader";
import { useMedia, WIDE_QUERY } from "../../ui/media";
import { DishArt } from "../../ui/kubi/Dish";
import { FillRing, Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { isPhotoPlaceholder, Lightbox, Photo } from "../../ui/photo";
import { pushToast } from "../../ui/toasts";
import { plural } from "./units";
import { FoodFrame } from "./chrome";
import { dayDishes } from "./collage";
import { DayCollage } from "./DayCollage";
import { pickWeekHero } from "./hero";
import {
  asFoodConflict,
  useClearFoodPlanSlot,
  useCurrentFoodGenerationJob,
  useFoodComments,
  useFoodGenerationJob,
  useFoodPlan,
  useFoodPrefs,
  useGenerateFoodPlan,
  usePutFoodDinnerOnLunch,
  useReopenFoodPlanSlot,
  useSkipFoodPlanSlot,
  useSwapFoodPlanSlot,
} from "./data";
import { isFoodStreamConnected, useFoodStream } from "./stream";
import { openRecipe } from "./FoodScreen";
import { GenerationProgress } from "./GenerationProgress";
import { closeNested, openNested, useQueryParam } from "../../router/router";
import { NestedScreen } from "./NestedScreen";
import { ProposalsSection } from "./Proposals";
import { RecipeView } from "./RecipeView";
import { parseSlotParam, slotParam, type SlotTarget } from "./slotParam";
import { SwipeCards } from "./SwipeCards";
import { CookedDialog, MoveDialog, placedText, RatingDialog, ReplaceSearch, slotNote } from "./WeekDialogs";
import { CookScreen } from "./CookScreen";
import { useOnline } from "./online";
import {
  addDaysISO,
  addWeeksISO,
  browserTimeZone,
  currentMonday,
  dayHeading,
  dayMonthLabel,
  formatNum,
  mealLabel,
  mealsForDay,
  unsafeLabel,
  weekdayShort,
  weekDays,
  weekRangeLabel,
  zonedToday,
  mondayOfISO,
} from "./week";

/** The four balance counts of a week, each out of the planned dishes. */
/** Fish and legumes are plain counts: nobody aims at having them in every dish. */
function balanceItems(summary: FoodPlanSummary): Array<{ label: string; value: number; share: boolean }> {
  return [
    { label: "Много клетчатки", value: summary.fiber_high, share: true },
    { label: "Нежирное", value: summary.low_fat, share: true },
    { label: "Рыба", value: summary.fish, share: false },
    { label: "Бобовые", value: summary.legume, share: false },
  ];
}

/** Height / width of the photos in the header. */
const COLLAGE_RATIO = 0.51;

type RebuildBalance = "" | "fiber" | "protein" | "light";

const REBUILD_BALANCES: ReadonlyArray<{ value: RebuildBalance; label: string }> = [
  { value: "", label: "Обычный" },
  { value: "fiber", label: "Клетчатка" },
  { value: "protein", label: "Белок" },
  { value: "light", label: "Лёгкий" },
];

/**
 * «Пересобрать…» sheet of a day: what to rebuild (this day or the week)
 * and with which balance preset; the primary button label follows the
 * scope.
 */
function RebuildSheet({
  scope,
  balance,
  busy,
  onScope,
  onBalance,
  onClose,
  onSubmit,
}: {
  scope: "day" | "week";
  balance: RebuildBalance;
  busy: boolean;
  onScope: (scope: "day" | "week") => void;
  onBalance: (balance: RebuildBalance) => void;
  onClose: () => void;
  onSubmit: () => void;
}) {
  return (
    <Sheet
      title="Пересобрать"
      onClose={onClose}
      footer={
        <Button variant="primary" big block loading={busy} onClick={onSubmit}>
          <IconDice size={18} aria-hidden="true" />
          {scope === "day" ? "Пересобрать день" : "Пересобрать неделю"}
        </Button>
      }
    >
      <div className="food-rebuild">
        <div>
          <span className="cv-field__label">Что пересобрать</span>
          <Segmented
            label="Что пересобрать"
            value={scope}
            options={[
              { value: "day", label: "Этот день" },
              { value: "week", label: "Неделю" },
            ]}
            onChange={onScope}
          />
        </div>
        <div>
          <span className="cv-field__label">С каким упором</span>
          <Chips label="С каким упором" wrap value={balance} options={REBUILD_BALANCES} onChange={onBalance} />
        </div>
      </div>
    </Sheet>
  );
}

/**
 * «Неделя»: one compact head row (week arrows with the day buttons between
 * them), dish rows with photos, summary below the dishes and off-schedule
 * entries. Away from the current week the header shows a «Сегодня» button to
 * jump back; «Пересобрать…» with the dice icon sits at
 * the bottom of the day opens the rebuild sheet. A tile tap
 * opens the full-screen recipe; the «⋯» menu holds
 * Готовить/Приготовили/Пропустили/Вернуть/Заменить/Перенести/Убрать.
 * Refreshes on window focus; slot marks need a network connection.
 */
export function WeekPanel({
  workspaceId,
  initialWeek = null,
  onShownWeekChange,
  initialDay = null,
  onDayChange,
}: {
  workspaceId: string;
  /** Week selected by another tab or a deep link; null opens the current week. */
  initialWeek?: string | null;
  /** Reports the paged week to the shell, whose voice FAB speaks for it. */
  onShownWeekChange?: (week: string) => void;
  /** Day chosen before the panel was closed by another screen. */
  initialDay?: string | null;
  onDayChange?: (day: string | null) => void;
}) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();

  // The screens nested in the week live in the address: the browser «back»
  // closes them one by one.
  const replacing = parseSlotParam(useQueryParam("replace"));
  const swapping = parseSlotParam(useQueryParam("swap"));
  const viewId = useQueryParam("view");
  const setReplacing = (target: SlotTarget) => openNested({ replace: slotParam(target) });

  const target = replacing ?? swapping;
  const [week, setWeek] = useState<string | null>(target ? mondayOfISO(target.day) : initialWeek);
  const shownWeek = week ?? currentMonday(timeZone);

  useEffect(() => {
    onShownWeekChange?.(shownWeek);
  }, [shownWeek, onShownWeekChange]);
  const days = useMemo(() => weekDays(shownWeek), [shownWeek]);
  const today = zonedToday(timeZone);
  const [selectedDay, setSelectedDay] = useState<string | null>(target?.day ?? initialDay);
  useEffect(() => {
    onDayChange?.(selectedDay);
  }, [selectedDay, onDayChange]);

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
        : (shownDays.find((day) => day > today) ?? shownDays[shownDays.length - 1]);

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
  const [generateMode, setGenerateMode] = useState<"empty" | "all" | "day" | null>(null);
  // Kubi reports only a generation started on this device.
  const startedHere = useRef(false);
  const [rebuildOpen, setRebuildOpen] = useState(false);
  const [rebuildScope, setRebuildScope] = useState<"day" | "week">("day");
  const [rebuildBalance, setRebuildBalance] = useState<RebuildBalance>("");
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
      if (startedHere.current) {
        kubiReact("land");
      }
      void plan.refetch();
      void comments.refetch();
    } else {
      host.haptic("error");
      if (startedHere.current) {
        kubiReact("shake");
      }
      void host.showAlert(job.error ?? "Не удалось собрать неделю.");
    }
    // plan/comments/host are stable enough for this one-shot transition.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jobQuery.data, activeJobId]);
  const skipSlot = useSkipFoodPlanSlot();
  const reopenSlot = useReopenFoodPlanSlot();
  const dinnerOnLunch = usePutFoodDinnerOnLunch();
  const clearSlot = useClearFoodPlanSlot();
  const swapSlot = useSwapFoodPlanSlot();
  const [swappingKey, setSwappingKey] = useState<string | null>(null);

  const [cooking, setCooking] = useState<FoodPlanEntry | null>(null);
  const [cookMode, setCookMode] = useState<FoodPlanEntry | null>(null);
  const [rating, setRating] = useState<FoodPlanEntry | null>(null);
  const [moving, setMoving] = useState<FoodPlanEntry | null>(null);
  const [zoom, setZoom] = useState<{ url: string; title: string } | null>(null);
  const [adding, setAdding] = useState(false);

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
    setCooking(null);
    setCookMode(null);
    setRating(null);
    setMoving(null);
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

  async function handleGenerate(
    mode: "empty" | "all" | "day",
    balance: "fiber" | "protein" | "light" | null = null,
    day?: string,
  ) {
    if (generateMode !== null || generate.isPending || trackedJob?.status === "running") {
      return;
    }
    setGenerateMode(mode);
    setShownProgress(null);
    startedHere.current = true;
    try {
      const job = await generate.mutateAsync({
        params: { path: { id: workspaceId } },
        body: {
          week: shownWeek,
          mode: mode === "day" ? "all" : mode,
          ...(balance ? { balance } : {}),
          ...(day ? { day } : {}),
        },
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
      kubiReact("land");
      setGenerateMode(null);
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(conflictMessage(cause) ?? `Не удалось собрать неделю: ${describeApiError(cause)}`);
      setGenerateMode(null);
    }
  }

  function submitRebuild() {
    setRebuildOpen(false);
    const balance = rebuildBalance === "" ? null : rebuildBalance;
    if (rebuildScope === "day") {
      void handleGenerate("day", balance, shownDay);
    } else {
      void handleGenerate(entries.length > 0 ? "all" : "empty", balance);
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

  // «И на обед следующего дня». An occupied lunch comes back in the conflict,
  // also when it stands in the next week, which is not loaded here.
  async function handleNextLunch(entry: FoodPlanEntry, lunch?: FoodPlanEntry) {
    try {
      await dinnerOnLunch.mutateAsync({
        params: { path: { id: workspaceId, day: entry.day } },
        body: { version: entry.version, ...(lunch ? { lunch_version: lunch.version } : {}) },
      });
      host.haptic("success");
      pushToast(`«${entry.title}»: ${dayHeading(addDaysISO(entry.day, 1))}, обед.`);
    } catch (cause) {
      const current = asFoodConflict(cause)?.current;
      if (!lunch && current?.slot === "lunch") {
        if (await host.showConfirm(`На обед уже стоит «${current.title}». Заменить?`)) {
          await handleNextLunch(entry, current);
        }
        return;
      }
      host.haptic("error");
      await host.showAlert(conflictMessage(cause) ?? `Не удалось поставить на обед: ${describeApiError(cause)}`);
    }
  }

  /** The item for a dinner that is cooked and not eaten the next day yet. */
  function nextLunchItems(entry: FoodPlanEntry): MenuItem[] {
    const next = addDaysISO(entry.day, 1);
    const cooks = entry.slot === "dinner" && entry.cook_mode === "cook" && Boolean(entry.recipe_id);
    if (!cooks || entries.some((other) => other.leftover_of === entry.id && other.day === next && other.slot === "lunch")) {
      return [];
    }
    return [{ label: "И на обед следующего дня", icon: <IconPlus size={16} />, disabled: !online, onSelect: () => void handleNextLunch(entry) }];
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

  // One-tap swap to a ready-made alternative. An unsafe_recipe answer
  // (the alternative became unsafe since generation) asks before retrying
  // with allow_allergen; plan_changed refreshes the week — the same flow
  // as the manual replace.
  async function handleSwap(entry: FoodPlanEntry, recipeId: string, allowUnsafe = false): Promise<boolean> {
    const key = `${entry.day}|${entry.slot}`;
    setSwappingKey(key);
    try {
      const saved = await swapSlot.mutateAsync({
        params: { path: { id: workspaceId, day: entry.day, slot: entry.slot } },
        body: { recipe_id: recipeId, version: entry.version, ...(allowUnsafe ? { allow_allergen: true } : {}) },
      });
      host.haptic("success");
      pushToast(placedText(entry.day, entry.slot, saved?.title));
      void plan.refetch();
      return true;
    } catch (cause) {
      host.haptic("error");
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "unsafe_recipe") {
        const message = conflict.message ?? "Блюдо небезопасно для участника.";
        if (await host.showConfirm(`${message} Всё равно поставить?`)) {
          return await handleSwap(entry, recipeId, true);
        }
      } else if (conflict?.code === "plan_changed") {
        await host.showAlert(conflictMessage(cause) ?? "План изменился: неделя обновлена.");
        void plan.refetch();
      } else {
        await host.showAlert(`Не удалось заменить блюдо: ${describeApiError(cause)}`);
      }
    } finally {
      setSwappingKey(null);
    }
    return false;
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

  /** What is wrong or done with the dish, in words; null for a plain one. */
  function tileState(entry: FoodPlanEntry): { text: string; alarm: boolean } | null {
    // A cooked dish carries a named check mark instead of a word.
    const badge = entry.status === "cooked" ? null : statusBadge(entry);
    if (badge) {
      return { text: badge, alarm: false };
    }
    if (entry.unsafe_for.length > 0) {
      return { text: unsafeLabel(entry.unsafe_for.map((member) => member.display_name)), alarm: true };
    }
    return entry.warning ? { text: entry.warning, alarm: true } : null;
  }

  /** The only caption of a dish row: state, meal, day and calories. */
  function tileCaption(entry: FoodPlanEntry, showDay: boolean): string {
    const kcal = entry.kcal === null || entry.kcal === undefined ? null : `${formatNum(Math.round(entry.kcal))} ккал`;
    return [tileState(entry)?.text, mealLabel(entry.slot), showDay ? dayMonthLabel(entry.day) : null, kcal]
      .filter(Boolean)
      .join(" · ");
  }

  function menuItems(entry: FoodPlanEntry): MenuItem[] {
    const markDisabled = !online;
    if (entry.status === "cooked" || entry.status === "skipped") {
      const items: MenuItem[] = [{ label: "Вернуть", icon: <IconBack size={16} />, disabled: markDisabled, onSelect: () => void handleMark(entry, "reopen") }];
      if (entry.status === "skipped") {
        items.push({ label: "Перенести…", icon: <IconCalendar size={16} />, onSelect: () => setMoving(entry) });
      } else {
        items.push(...nextLunchItems(entry));
      }
      items.push({ label: "Убрать", icon: <IconTrash size={16} />, danger: true, onSelect: () => void handleClear(entry) });
      return items;
    }
    const items: MenuItem[] = [];
    if (entry.recipe_id) {
      items.push({ label: "Готовить", icon: <IconUtensils size={16} />, onSelect: () => setCookMode(entry) });
    }
    items.push(
      { label: "Приготовили", icon: <IconCheck size={16} />, disabled: markDisabled, onSelect: () => setCooking(entry) },
      ...nextLunchItems(entry),
      { label: "Заменить", icon: <IconSwap size={16} />, onSelect: () => setReplacing({ day: entry.day, slot: entry.slot }) },
      { label: "Пропустили", icon: <IconClose size={16} />, disabled: markDisabled, onSelect: () => void handleMark(entry, "skip") },
      { label: "Убрать", icon: <IconTrash size={16} />, danger: true, onSelect: () => void handleClear(entry) },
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

  function hasSwapCards(entry: FoodPlanEntry): boolean {
    return entry.status === "planned" && entry.cook_mode !== "leftover" && entry.slot !== "snack" && entry.alternatives.length > 0;
  }

  /** The round picture of a row; a press on a photo opens it full screen. */
  function renderThumb(photo: string | null | undefined, title: string) {
    const art = isPhotoPlaceholder(photo);
    return (
      <span className={art ? "kb-row__lead kb-row__lead--picture food-thumb food-thumb--art" : "kb-row__lead kb-row__lead--picture food-thumb"}>
        {art ? <DishArt /> : <Photo url={photo} alt={title} onOpen={() => setZoom({ url: photo as string, title })} />}
      </span>
    );
  }

  function renderTile(entry: FoodPlanEntry, meal: string, showDay: boolean) {
    const title = `${meal}${showDay ? `, ${dayMonthLabel(entry.day)}` : ""}: ${entry.title}`;
    const showAlts = hasSwapCards(entry);
    const current = (next?: ReactNode) => (
      <div className="kb-row food-tile">
        {renderThumb(entry.photo, entry.title)}
        <button type="button" className="kb-row__main food-open" aria-label={`Открыть рецепт: ${title}`} onClick={() => openEntry(entry)}>
          <span className="kb-row__title">{entry.title}</span>
          <span className={tileState(entry)?.alarm ? "kb-row__sub kb-row__sub--wrap" : "kb-row__sub"}>{tileCaption(entry, showDay)}</span>
        </button>
        <span className="food-tile__tail">
          {entry.status === "cooked" && (
            <span className="food-tile__done" role="img" aria-label="Приготовлено">
              <IconCheck size={20} />
            </span>
          )}
          {next}
          <Menu label={`Действия: ${entry.title}`} items={menuItems(entry)} />
        </span>
      </div>
    );
    if (!showAlts) {
      return current();
    }
    // Keyed by the standing dish: after a swap the strip starts over.
    return (
      <SwipeCards
        key={entry.recipe_id}
        label={`Блюдо и запасные варианты: ${entry.title}`}
        count={entry.alternatives.length + 1}
      >
        {(nextButton) => [
          current(nextButton(0)),
          ...entry.alternatives.map((alt, index) => (
            <div key={alt.recipe_id} className="kb-row food-tile">
              {renderThumb(alt.photo, alt.title)}
              <button
                type="button"
                className="kb-row__main food-open"
                aria-label={`Открыть вариант: ${alt.title}`}
                onClick={() => openNested({ swap: slotParam({ day: entry.day, slot: entry.slot }), view: alt.recipe_id })}
              >
                <span className="kb-row__title">{alt.title}</span>
                <span className="kb-row__sub">
                  Вариант
                  {alt.total_min !== null && alt.total_min !== undefined ? ` · ${alt.total_min} мин` : ""}
                </span>
              </button>
              <span className="food-tile__tail">
                <button
                  type="button"
                  className="kb-link"
                  disabled={swappingKey !== null || !online}
                  aria-label={`Заменить на: ${alt.title}`}
                  onClick={() => void handleSwap(entry, alt.recipe_id)}
                >
                  Выбрать
                </button>
                {nextButton(index + 1)}
              </span>
            </div>
          )),
        ]}
      </SwipeCards>
    );
  }

  function renderSlot(day: string, slot: FoodMeal, entry: FoodPlanEntry | undefined, showDay: boolean) {
    const dayComments = slotComments.filter((comment) => comment.day === day && comment.slot === slot);
    if (!entry) {
      return (
        <li key={`${day}|${slot}`} className="kb-item">
          <div className="kb-row food-tile">
            <span className="kb-row__lead kb-row__lead--picture" aria-hidden="true">
              <span className="food-tile__blank">
                <IconUtensils size={22} />
              </span>
            </span>
            <button
              type="button"
              className="kb-row__main food-open"
              aria-label={`Подобрать: ${mealLabel(slot)}${showDay ? `, ${dayMonthLabel(day)}` : ""}`}
              onClick={() => setReplacing({ day, slot })}
            >
              <span className="kb-row__title">{mealLabel(slot)}</span>
              <span className="kb-row__sub food-tile__pick">Выбрать блюдо</span>
            </button>
          </div>
        </li>
      );
    }
    return (
      <li key={`${day}|${slot}`} className="kb-item">
        {renderTile(entry, mealLabel(slot), showDay)}
        {dayComments.length > 0 && (
          <ul className="food-slot__comments" aria-label="Комментарии к слоту">
            {dayComments.map((comment) => (
              <li key={comment.id}>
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
  // The planner never fills past days, so a past week offers no building.
  const weekIsPast = shownWeek < currentMonday(timeZone);
  const picked = pickWeekHero(entries, shownDay ?? today, today);
  // Meals are due that day, they are just not chosen yet.
  const hero =
    !picked.empty && !dayHasEntries && meals.length > 0
      ? { ...picked, title: "Пока пусто", text: "Выберите блюда на этот день" }
      : picked.empty && weekIsPast
        ? { ...picked, text: "На эту неделю ничего не планировали", kubiLabel: "Куби спокоен" }
        : picked;
  // The photos of the day fill the header; their names stand in the list below.
  const dishes = dayDishes(entries, shownDay ?? today);
  // Beside the side menu the list with its thumbnails is in sight at once.
  const wide = useMedia(WIDE_QUERY);
  const collage = !wide && dishes.some((entry) => !isPhotoPlaceholder(entry.photo));
  const liveJob = jobQuery.data?.status === "running" ? jobQuery.data : trackedJob?.status === "running" ? trackedJob : null;
  const generatingMode = liveJob?.mode ?? generateMode ?? (generate.isPending ? entries.length > 0 ? "all" : "empty" : null);
  const generating = generatingMode !== null || liveJob !== null;
  const kubi = (
    <Kubi app="food" mood={hero.mood} fill={hero.fill} steam={hero.mood === "cook"} tumbling={generating} label={hero.kubiLabel} />
  );
  const generationLabel = liveJob?.stage
    ? liveJob.stage
    : generateMode === "day" || generatingMode === "day"
      ? "Переделываем день…"
      : generatingMode === "all"
        ? "Переделываем неделю…"
        : "Собираем неделю…";
  const generationProgress = liveJob
    ? (shownProgress ?? liveJob.progress)
    : generating
      ? (shownProgress ?? 0.05)
      : null;

  const pager = (
    <div className="food-week__top">
      {!weekIsCurrent && (
        <button
          type="button"
          className="cv-iconbtn"
          title="Сегодня"
          onClick={() => {
            setWeek(null);
            setSelectedDay(null);
          }}
        >
          <IconCalendar size={20} aria-hidden="true" />
          <span className="cv-sr-only">Сегодня</span>
        </button>
      )}
      <div className="food-week__pager" role="group" aria-label={`Неделя: ${weekRangeLabel(shownWeek)}`}>
        <button
          type="button"
          className="cv-iconbtn"
          aria-label="Предыдущая неделя"
          onClick={() => {
            setWeek(addWeeksISO(shownWeek, -1));
            setSelectedDay(addDaysISO(shownDay, -7));
          }}
        >
          <span aria-hidden="true">‹</span>
        </button>
        <button
          type="button"
          className="cv-iconbtn"
          aria-label="Следующая неделя"
          onClick={() => {
            setWeek(addWeeksISO(shownWeek, 1));
            setSelectedDay(addDaysISO(shownDay, 7));
          }}
        >
          <span aria-hidden="true">›</span>
        </button>
      </div>
    </div>
  );

  const dayStrip = (
          <div className="food-days" role="group" aria-label="Дни недели">
            {shownDays.map((day) => {
              const count = entries.filter((entry) => entry.day === day).length;
              return (
                <button
                  key={day}
                  type="button"
                  className="food-day"
                  data-today={day === today ? "true" : undefined}
                  aria-current={day === today ? "date" : undefined}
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
  );

  // A ready-made variant opened from the strip of a dish.
  const swapped = swapping && viewId !== null ? entryBySlot.get(`${swapping.day}|${swapping.slot}`) : undefined;

  const actions =
    plan.isSuccess && hero.empty && !weekIsPast ? (
      <HeroButton loading={generate.isPending} disabled={generating} onClick={() => void handleGenerate("empty")}>
        <IconDice size={18} aria-hidden="true" />
        Собрать неделю
      </HeroButton>
    ) : undefined;

  return (
    <div className="food-week">
      {replacing ? (
        <NestedScreen>
          <ReplaceSearch
            workspaceId={workspaceId}
            day={replacing.day}
            slot={replacing.slot}
            entry={entryBySlot.get(`${replacing.day}|${replacing.slot}`)}
            onClose={(done) => {
              closeNested(["replace", "view"], { steps: done && viewId !== null ? 2 : 1, done });
              closeDialogs();
            }}
          />
        </NestedScreen>
      ) : (
        <div className="food-week__main" hidden={swapped !== undefined}>
        <FoodFrame
          title={weekRangeLabel(shownWeek)}
          shortTitle={weekRangeLabel(shownWeek)}
          right={pager}
          lead={dayStrip}
          heroTitle={plan.isSuccess && !collage ? hero.title : undefined}
          heroText={plan.isSuccess && !collage ? hero.text : undefined}
          actions={actions}
          cover={collage ? COLLAGE_RATIO : undefined}
          fold={collage}
          visual={collage ? <DayCollage entries={dishes} ratio={COLLAGE_RATIO} onOpen={openEntry} /> : kubi}
          notices={
            <>
            {generating && (
              <div className="food-week__generation">
                <GenerationProgress label={generationLabel} progress={generationProgress} />
              </div>
            )}

            <ProposalsSection workspaceId={workspaceId} />

            {plan.isPending && <Skeleton rows={3} />}
            {plan.isError && (
              <Notice tone="error">
                <span>
                  Не удалось загрузить неделю: {describeApiError(plan.error)}{" "}
                  <button type="button" className="kb-link" onClick={() => void plan.refetch()}>
                    Повторить
                  </button>
                </span>
              </Notice>
            )}
            {plan.isSuccess && !online && (
              <Notice>
                <span>Отметки слота без сети недоступны: нужна сеть.</span>
              </Notice>
            )}
            </>
          }
        >
      {plan.isSuccess && (
        <>
          <section aria-label={dayHeading(shownDay)}>
            {dayOff ? (
              <div className="food-week__off">
                <EmptyState title="В этот день готовки нет">Блюдо или перекус можно добавить кнопками ниже.</EmptyState>
              </div>
            ) : (
              <ul className="kb-rows kb-rows--picture food-meals" aria-label="Приёмы пищи">
                {meals.map((slot) => renderSlot(shownDay, slot, entryBySlot.get(`${shownDay}|${slot}`), false))}
                {snackEntry && renderSlot(shownDay, "snack", snackEntry, false)}
              </ul>
            )}
            <div className="cv-adds food-week__adds">
              <AddButton aria-label="Добавить блюдо" onClick={() => setAdding(true)}>
                Блюдо
              </AddButton>
              {!snackEntry && (
                <AddButton
                  aria-label={`Добавить перекус: ${dayMonthLabel(shownDay)}`}
                  onClick={() => setReplacing({ day: shownDay, slot: "snack" })}
                >
                  Перекус
                </AddButton>
              )}
            </div>
          </section>

          <div className="kb-group food-balance__head">
            {plan.data && entries.length > 0 ? <h2 className="food-balance__title">Баланс недели</h2> : <span />}
            {!weekIsPast && (
              <button
                type="button"
                disabled={generating}
                onClick={() => {
                  setRebuildScope("day");
                  setRebuildBalance("");
                  setRebuildOpen(true);
                }}
              >
                Пересобрать…
              </button>
            )}
          </div>
          {plan.data && entries.length > 0 && (
            <section aria-label="Баланс недели">
              <ul className="kb-rows">
                {balanceItems(plan.data.summary).map((item) => (
                  <li key={item.label} className="kb-row">
                    <span className="kb-row__main">
                      <span className="kb-row__title">{item.label}</span>
                    </span>
                    <span className="kb-row__value">
                      {item.share ? (
                        <>
                          <FillRing fill={plan.data.summary.total > 0 ? item.value / plan.data.summary.total : 0} />
                          {formatNum(item.value)} из {formatNum(plan.data.summary.total)}
                        </>
                      ) : (
                        `${formatNum(item.value)} ${plural(item.value, ["раз", "раза", "раз"])}`
                      )}
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {offSchedule.length > 0 && (
            <section aria-label="Вне расписания">
              <h2 className="kb-group">Вне расписания</h2>
              <ul className="kb-rows kb-rows--picture" aria-label="Блюда вне расписания">
                {offSchedule.map((entry) => renderSlot(entry.day, entry.slot, entry, true))}
              </ul>
            </section>
          )}

          {rebuildOpen && (
            <RebuildSheet
              scope={rebuildScope}
              balance={rebuildBalance}
              busy={generate.isPending}
              onScope={setRebuildScope}
              onBalance={setRebuildBalance}
              onClose={() => setRebuildOpen(false)}
              onSubmit={submitRebuild}
            />
          )}
        </>
      )}
        </FoodFrame>
        </div>
      )}
      {adding && (
        <Sheet title={`Куда добавить: ${dayMonthLabel(shownDay)}`} onClose={() => setAdding(false)}>
          <ul className="kb-rows food-addto">
            {[...new Set<FoodMeal>([...meals, "snack"])]
              .filter((slot) => (entryBySlot.get(`${shownDay}|${slot}`)?.status ?? "planned") === "planned")
              .map((slot) => (
                <li key={slot} className="kb-row">
                  <button
                    type="button"
                    className="kb-row__main"
                    onClick={() => {
                      setAdding(false);
                      setReplacing({ day: shownDay, slot });
                    }}
                  >
                    <span className="kb-row__title">{mealLabel(slot)}</span>
                    <span className="kb-row__sub kb-row__sub--wrap">
                      {entryBySlot.has(`${shownDay}|${slot}`) ? `Заменит: ${entryBySlot.get(`${shownDay}|${slot}`)?.title}` : "Свободно"}
                    </span>
                  </button>
                </li>
              ))}
          </ul>
        </Sheet>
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
      {swapped && viewId !== null && (
        <NestedScreen key={viewId}>
          <RecipeView
            workspaceId={workspaceId}
            recipeId={viewId}
            note={slotNote(swapped, swapped.title)}
            chooseLabel={`Поставить на ${mealLabel(swapped.slot).toLowerCase()}`}
            chooseBusy={swappingKey !== null}
            onChoose={(chosen) =>
              void handleSwap(swapped, chosen).then((done) => {
                if (done) {
                  closeNested(["swap", "view"], { done });
                }
              })
            }
            onClose={() => closeNested(["swap", "view"])}
          />
        </NestedScreen>
      )}
      {zoom && <Lightbox url={zoom.url} alt={zoom.title} onClose={() => setZoom(null)} />}
    </div>
  );
}
