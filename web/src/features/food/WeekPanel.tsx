import { useEffect, useMemo, useState } from "react";

import type { FoodMeal, FoodPlanComment, FoodPlanEntry } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, EmptyState, Notice } from "../../ui/controls";
import { plural } from "./units";
import {
  asFoodConflict,
  useClearFoodPlanSlot,
  useCreateFoodComment,
  useDeleteFoodComment,
  useFoodComments,
  useFoodPlan,
  useFoodPrefs,
  useGenerateFoodPlan,
  useReopenFoodPlanSlot,
  useSkipFoodPlanSlot,
} from "./data";
import { isFoodStreamConnected, useFoodStream } from "./stream";
import { ProposalsSection } from "./Proposals";
import { VoiceMic } from "./VoiceSheet";
import { CookedDialog, MoveDialog, RatingDialog, ReplaceDialog } from "./WeekDialogs";
import { CookScreen } from "./CookScreen";
import {
  addWeeksISO,
  browserTimeZone,
  currentMonday,
  dayHeading,
  dayMonthLabel,
  DEFAULT_MEALS,
  isWeekendDay,
  mealLabel,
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
 * «Неделя»: week pager, day strip, slots with one-tap actions, summary,
 * off-schedule entries and day comments. Refreshes on window focus; slot
 * marks need a network connection.
 */
export function WeekPanel({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();

  const [week, setWeek] = useState<string | null>(null);
  const shownWeek = week ?? currentMonday(timeZone);
  const days = useMemo(() => weekDays(shownWeek), [shownWeek]);
  const today = zonedToday(timeZone);
  const [selectedDay, setSelectedDay] = useState<string | null>(null);
  const shownDay = selectedDay !== null && days.includes(selectedDay) ? selectedDay : days.includes(today) ? today : days[0];

  const plan = useFoodPlan(workspaceId, shownWeek);
  const comments = useFoodComments(workspaceId, shownWeek);
  useFoodStream(workspaceId, shownWeek);
  const entries = useMemo(() => plan.data?.entries ?? [], [plan.data]);
  const entryBySlot = useMemo(() => new Map(entries.map((entry) => [`${entry.day}|${entry.slot}`, entry])), [entries]);

  const meals = useMemo<ReadonlyArray<FoodMeal>>(() => {
    const scheduled = prefs.data?.meals;
    if (!scheduled) {
      return DEFAULT_MEALS;
    }
    return isWeekendDay(shownDay) ? scheduled.weekend : scheduled.weekday;
  }, [prefs.data, shownDay]);

  const offSchedule = useMemo(() => entries.filter((entry) => entry.off_schedule), [entries]);
  const slotComments = useMemo(() => (comments.data?.items ?? []).filter((comment) => comment.slot), [comments.data]);

  const generate = useGenerateFoodPlan();
  const skipSlot = useSkipFoodPlanSlot();
  const reopenSlot = useReopenFoodPlanSlot();
  const clearSlot = useClearFoodPlanSlot();

  const [result, setResult] = useState<string | null>(null);
  const [replacing, setReplacing] = useState<SlotTarget | null>(null);
  const [cooking, setCooking] = useState<FoodPlanEntry | null>(null);
  const [cookMode, setCookMode] = useState<FoodPlanEntry | null>(null);
  const [rating, setRating] = useState<FoodPlanEntry | null>(null);
  const [moving, setMoving] = useState<FoodPlanEntry | null>(null);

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

  async function handleGenerate(mode: "empty" | "all") {
    if (
      mode === "all" &&
      !(await host.showConfirm("«Собрать заново» заменит все запланированные блюда недели с сегодняшнего дня. Продолжить?"))
    ) {
      return;
    }
    try {
      const done = await generate.mutateAsync({ params: { path: { id: workspaceId } }, body: { week: shownWeek, mode } });
      const count = done.entries.length;
      setResult(`Готово: ${count} ${plural(count, ["блюдо", "блюда", "блюд"])}.`);
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setResult(null);
      await host.showAlert(conflictMessage(cause) ?? `Не удалось собрать неделю: ${describeApiError(cause)}`);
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

  function renderActions(entry: FoodPlanEntry) {
    const markDisabled = !online;
    if (entry.status === "cooked" || entry.status === "skipped") {
      return (
        <div className="food-slot__actions">
          <Button size="s" disabled={markDisabled} onClick={() => void handleMark(entry, "reopen")}>
            Вернуть
          </Button>
          {entry.status === "skipped" && (
            <Button size="s" disabled={markDisabled} onClick={() => setMoving(entry)}>
              Перенести…
            </Button>
          )}
        </div>
      );
    }
    return (
      <div className="food-slot__actions">
        <Button size="s" disabled={markDisabled} onClick={() => setCooking(entry)}>
          Приготовили
        </Button>
        {entry.recipe_id && (
          <Button size="s" onClick={() => setCookMode(entry)}>
            Готовить
          </Button>
        )}
        <Button size="s" onClick={() => setReplacing({ day: entry.day, slot: entry.slot })}>
          Заменить
        </Button>
        <Button size="s" disabled={markDisabled} onClick={() => void handleMark(entry, "skip")}>
          Пропустили
        </Button>
        <Button size="s" variant="ghost" aria-label={`Убрать ${entry.title} из плана`} onClick={() => void handleClear(entry)}>
          Убрать
        </Button>
      </div>
    );
  }

  function renderSlot(day: string, slot: FoodMeal, entry: FoodPlanEntry | undefined, showDay: boolean) {
    const dayComments = slotComments.filter((comment) => comment.day === day && comment.slot === slot);
    if (!entry) {
      return (
        <li key={`${day}|${slot}`} className="card food-slot food-slot--empty">
          <div className="food-slot__head">
            <span className="food-slot__meal">{mealLabel(slot)}</span>
            {showDay && <span className="food-slot__day">{dayMonthLabel(day)}</span>}
          </div>
          <p className="food-slot__empty">Пусто</p>
          <div className="food-slot__actions">
            <Button size="s" onClick={() => setReplacing({ day, slot })}>
              Подобрать
            </Button>
          </div>
        </li>
      );
    }
    const badge = statusBadge(entry);
    const unsafe = entry.unsafe_for.length > 0;
    return (
      <li key={`${day}|${slot}`} className="card food-slot">
        <div className="food-slot__head">
          <span className="food-slot__meal">{mealLabel(slot)}</span>
          {showDay && <span className="food-slot__day">{dayMonthLabel(day)}</span>}
          {badge && <span className="badge">{badge}</span>}
        </div>
        <p className="food-slot__title">{entry.title}</p>
        {unsafe && <p className="food-slot__unsafe">{unsafeLabel(entry.unsafe_for.map((member) => member.display_name))}</p>}
        {entry.warning && <p className="food-slot__warn">{entry.warning}</p>}
        {renderActions(entry)}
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

  return (
    <div className="food-week">
      <div className="food-week__pager" role="group" aria-label="Листание недель">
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
        <p className="food-week__title" aria-live="polite">
          {weekRangeLabel(shownWeek)}
        </p>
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
        {!weekIsCurrent && (
          <Button
            size="s"
            onClick={() => {
              setWeek(null);
              setSelectedDay(null);
            }}
          >
            Сегодня
          </Button>
        )}
      </div>

      <ProposalsSection workspaceId={workspaceId} />

      {result && (
        <Notice title="Неделя собрана">
          <span>{result}</span>
          <Button size="s" variant="ghost" onClick={() => setResult(null)}>
            Скрыть
          </Button>
        </Notice>
      )}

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
          Нажмите «Собрать неделю» — подбор учтёт посуду, аллергии и время.
          <span className="food-empty__action">
            <Button variant="primary" loading={generate.isPending} onClick={() => void handleGenerate("empty")}>
              Собрать неделю
            </Button>
          </span>
        </EmptyState>
      )}

      {plan.isSuccess && entries.length > 0 && (
        <>
          <div className="food-week__generate">
            <Button size="s" loading={generate.isPending} onClick={() => void handleGenerate("all")}>
              Собрать заново
            </Button>
            <VoiceMic workspaceId={workspaceId} screen="week" week={shownWeek} />
          </div>
          <section className="card food-summary" aria-label="Баланс недели">
            <ul className="food-summary__list">
              {summaryItems(plan.data.summary).map((item) => (
                <li key={item.label} className="food-summary__item">
                  <span className="food-summary__label">{item.label}</span>
                  <span className="food-summary__value">{item.text}</span>
                </li>
              ))}
            </ul>
          </section>
        </>
      )}

      {plan.isSuccess && (
        <>
          <div className="food-days" role="group" aria-label="Дни недели">
            {days.map((day) => {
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

          <section aria-label={dayHeading(shownDay)}>
            <h2 className="page__subtitle">{dayHeading(shownDay)}</h2>
            {!online && <p className="page__state">Отметки слота без сети недоступны: нужна сеть.</p>}
            <ul className="card-list" aria-label="Приёмы пищи">
              {meals.map((slot) => renderSlot(shownDay, slot, entryBySlot.get(`${shownDay}|${slot}`), false))}
            </ul>
          </section>

          {offSchedule.length > 0 && (
            <section aria-label="Вне расписания">
              <h2 className="page__subtitle">Вне расписания</h2>
              <ul className="card-list" aria-label="Блюда вне расписания">
                {offSchedule.map((entry) => renderSlot(entry.day, entry.slot, entry, true))}
              </ul>
            </section>
          )}

          <DayComments workspaceId={workspaceId} day={shownDay} comments={comments.data?.items ?? []} />
        </>
      )}

      {replacing && (
        <ReplaceDialog
          workspaceId={workspaceId}
          day={replacing.day}
          slot={replacing.slot}
          entry={entryBySlot.get(`${replacing.day}|${replacing.slot}`)}
          onClose={closeDialogs}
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
    </div>
  );
}
