// Cook mode (story F8-3): one step per screen, tap zones on the left and
// right fifths, equipment before the first step, ingredients drawer from any
// step, timers from the text or the markup, A−/A+ font size, wake lock with a
// banner fallback, dark screen, targets of at least 52 px. «Приготовили»
// reuses the F8-1 write-off and rating dialogs for a plan entry; a recipe
// outside the plan only asks for a rating (F3-3). The recipe is cached in
// IndexedDB after the first opening and opens offline; step photos come
// from the HTTP cache of the browser.

import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { FillRing, Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { useScrollLock } from "../../ui/scrollLock";

import type { FoodPlanEntry, FoodRecipeCard } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton, useVerticalSwipeLock } from "../../host/HostContext";
import { Button, Notice, Sheet, TextField } from "../../ui/controls";
import { equipmentLabel, haveLabel, scaleIngredient, servingsFactor, servingsMultiplier } from "./catalog";
import {
  beepOn,
  clampCookFont,
  cookStepMarks,
  createCookAudio,
  describeCookTimer,
  formatCountdown,
  rungLabel,
  loadCookFont,
  parseCookTimers,
  remainingSeconds,
  saveCookFont,
  splitAnnotated,
  stepTimers,
  supportsWakeLock,
  vibrateCookTimer,
  type CookMark,
  type CookSegment,
} from "./cook";
import { loadCookRecipe, saveCookRecipe } from "./cookCache";
import { useOnline } from "./online";
import { useCancelFoodTimer, useFoodRecipe, useFoodTimerPhone, useFoodTimers, useSetFoodFeedback, useStartFoodTimer } from "./data";
import { localEndsAt, TimerAlarmSettings } from "./timers";
import { formatNum } from "./week";
import { CookedDialog, RatingDialog } from "./WeekDialogs";

import { HAVE_FILL } from "./hero";

import "../../ui/rows.css";
import "./recipe.css";
import "./cook.css";

/** A running timer: the end time rules, never ticks (DESIGN §13). */
interface CookTimer {
  id: number;
  label: string;
  seconds: number;
  endsAt: number;
  fired: boolean;
  /** Set once the server keeps the timer; without it the timer is local only. */
  serverId?: string;
  /** The server has listed it, so its absence means it was stopped elsewhere. */
  listed?: boolean;
}

/** Stars and a reason (F3-3) for a recipe cooked outside the plan. */
function CookFeedback({ workspaceId, recipe }: { workspaceId: string; recipe: FoodRecipeCard }) {
  const host = useHost();
  const feedback = useSetFoodFeedback();
  const [stars, setStars] = useState(0);
  const [reason, setReason] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);

  const recognized = recipe.ingredients.filter((line) => line.ingredient_id !== null);

  async function submit() {
    if (stars < 1) {
      return;
    }
    setBusy(true);
    try {
      await feedback.mutateAsync({
        params: { path: { id: workspaceId, rid: recipe.id } },
        body: {
          stars,
          ...(reason !== "" ? { reason } : {}),
          ...(note.trim() !== "" ? { note: note.trim() } : {}),
        },
      });
      host.haptic("success");
      setSaved(true);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось сохранить оценку: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  if (saved) {
    return <p className="food-cook__state" role="status">Оценка сохранена: спасибо!</p>;
  }

  return (
    <section className="food-cook__rate" aria-label="Оценка блюда">
      <h3 className="food-cook__sub">Как получилось?</h3>
      <div className="food-cook__stars" role="group" aria-label="Оценка от 1 до 5">
        {[1, 2, 3, 4, 5].map((value) => (
          <button
            key={value}
            type="button"
            className="food-cook__star"
            aria-pressed={stars === value}
            aria-label={`Оценить на ${value}`}
            onClick={() => setStars(value)}
          >
            <span aria-hidden="true">{value <= stars ? "★" : "☆"}</span>
          </button>
        ))}
      </div>
      <label className="cv-field">
        <span className="cv-field__label">Почему не подошло</span>
        <select className="cv-input cv-input--select" value={reason} onChange={(event) => setReason(event.target.value)}>
          <option value="">Без причины</option>
          <option value="fatty">Жирно</option>
          <option value="long">Долго</option>
          <option value="spicy">Остро</option>
          {recognized.map((line) => (
            <option key={line.pos} value={`dislike:${line.ingredient_id as string}`}>
              Не люблю: {line.ingredient_name ?? line.raw}
            </option>
          ))}
        </select>
      </label>
      <TextField label="Заметка" placeholder="Например: в следующий раз меньше соли" value={note} maxLength={1000} onChange={(event) => setNote(event.target.value)} />
      <Button variant="primary" big block disabled={stars < 1} loading={busy} onClick={() => void submit()}>
          Оценить
      </Button>
    </section>
  );
}

/**
 * Cook mode of one recipe. `entry` is the plan entry the recipe was opened
 * from; without it the «Приготовили» button only asks for a rating and never
 * writes anything off.
 */
export function CookScreen({
  workspaceId,
  recipeId,
  entry = null,
  onClose,
}: {
  workspaceId: string;
  recipeId: string;
  entry?: FoodPlanEntry | null;
  onClose: () => void;
}) {
  useScrollLock();
  useVerticalSwipeLock();
  const host = useHost();
  const online = useOnline();
  const card = useFoodRecipe(workspaceId, recipeId);
  const [servings, setServings] = useState<number | null>(null);
  // -1 shows the equipment list before the first step (FR-REC-5).
  const [position, setPosition] = useState(-1);
  const [ingredientsOpen, setIngredientsOpen] = useState(false);
  const [fontSize, setFontSize] = useState(loadCookFont);
  const [timers, setTimers] = useState<CookTimer[]>([]);
  const [timerAlert, setTimerAlert] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [flow, setFlow] = useState<"idle" | "writeoff" | "rate">("idle");
  const [rated, setRated] = useState(false);
  const [flash, setFlash] = useState(false);
  const [wake, setWake] = useState<"unknown" | "on" | "off">("unknown");
  const [cached, setCached] = useState<FoodRecipeCard | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const audioRef = useRef<AudioContext | null>(null);
  const idRef = useRef(1);
  const flashTimer = useRef<number | null>(null);
  const serverTimers = useFoodTimers(workspaceId);
  const startServerTimer = useStartFoodTimer();
  const cancelServerTimer = useCancelFoodTimer();
  const alarm = useFoodTimerPhone(workspaceId);
  const [alarmOpen, setAlarmOpen] = useState(false);
  // The phone question opens by itself once per cooking; then the button stays.
  const alarmAsked = useRef(false);
  const noPhone = alarm.data?.available === true && !alarm.data.selected;
  const stopped = useRef(new Set<string>());
  // Local ids stopped before the server answered with its id.
  const droppedEarly = useRef(new Set<number>());

  // Timers started earlier or on another device appear here; a listed one that
  // disappears was stopped there.
  const serverList = serverTimers.data;
  const serverAt = serverTimers.dataUpdatedAt;
  useEffect(() => {
    if (!serverList) {
      return;
    }
    setTimers((current) => {
      const byId = new Map(serverList.timers.map((timer) => [timer.id, timer]));
      const kept = current
        .filter((timer) => !timer.serverId || !timer.listed || byId.has(timer.serverId))
        .map((timer) => (timer.serverId && byId.has(timer.serverId) ? { ...timer, listed: true } : timer));
      const known = new Set(kept.map((timer) => timer.serverId));
      const added = serverList.timers
        .filter((timer) => !known.has(timer.id) && !stopped.current.has(timer.id))
        .map((timer) => ({
          id: idRef.current++,
          label: timer.label,
          seconds: timer.seconds,
          endsAt: localEndsAt(timer.ends_at, serverList.server_time, serverAt),
          fired: timer.rung,
          serverId: timer.id,
          listed: true,
        }));
      return [...kept, ...added];
    });
  }, [serverList, serverAt]);
  useHostBackButton(onClose);

  // The opened recipe stays on the device for the offline mode (NFR-OFF-2).
  useEffect(() => {
    if (card.data) {
      void saveCookRecipe(card.data).catch(() => undefined);
    }
  }, [card.data]);
  useEffect(() => {
    if (card.isError) {
      void loadCookRecipe(recipeId)
        .then((recipe) => setCached(recipe))
        .catch(() => undefined);
    }
  }, [card.isError, recipeId]);

  // Wake lock while cooking; the banner shows when it is unavailable.
  useEffect(() => {
    let lock: { release: () => Promise<void> } | null = null;
    let cancelled = false;
    async function acquire() {
      if (!supportsWakeLock()) {
        if (!cancelled) {
          setWake("off");
        }
        return;
      }
      try {
        const sentinel = await navigator.wakeLock.request("screen");
        if (cancelled) {
          await sentinel.release().catch(() => undefined);
          return;
        }
        lock = sentinel;
        setWake("on");
        sentinel.addEventListener("release", () => {
          if (!cancelled) {
            setWake("off");
          }
        });
      } catch {
        if (!cancelled) {
          setWake("off");
        }
      }
    }
    function onVisible() {
      if (document.visibilityState === "visible") {
        void acquire();
      }
    }
    void acquire();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelled = true;
      document.removeEventListener("visibilitychange", onVisible);
      if (lock) {
        void lock.release().catch(() => undefined);
      }
    };
  }, []);

  // One clock for every timer: remaining time derives from the end time, so a
  // slow tick or a background tab never drifts the countdown. Fired timers
  // beep (unlocked by the first tap), vibrate where supported and blink
  // otherwise; the list stays visible on any step.
  useEffect(() => {
    function fire() {
      if (audioRef.current) {
        beepOn(audioRef.current);
      } else {
        vibrateCookTimer();
        setFlash(true);
        if (flashTimer.current !== null) {
          window.clearTimeout(flashTimer.current);
        }
        flashTimer.current = window.setTimeout(() => setFlash(false), 8000);
      }
      vibrateCookTimer();
      host.haptic("success");
      kubiReact("alarm");
    }
    const tick = window.setInterval(() => {
      const at = Date.now();
      setNow(at);
      setTimers((current) => {
        if (!current.some((timer) => !timer.fired && remainingSeconds(timer.endsAt, at) <= 0)) {
          return current;
        }
        return current.map((timer) => {
          if (!timer.fired && remainingSeconds(timer.endsAt, at) <= 0) {
            fire();
            setTimerAlert(`Таймер готов: ${timer.label}`);
            return { ...timer, fired: true };
          }
          return timer;
        });
      });
    }, 500);
    return () => window.clearInterval(tick);
  }, [host]);

  useEffect(
    () => () => {
      if (flashTimer.current !== null) {
        window.clearTimeout(flashTimer.current);
      }
    },
    [],
  );

  // Arrow keys flip steps on a connected keyboard.
  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (event.key === "ArrowRight") {
        setPosition((current) => current + 1);
      } else if (event.key === "ArrowLeft") {
        setPosition((current) => Math.max(-1, current - 1));
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const data = card.data ?? cached;
  const shownServings = Math.min(12, Math.max(1, servings ?? entry?.servings ?? data?.servings ?? 4));
  const factor = data ? servingsFactor(data.servings, shownServings) : 1;
  const multiplier = data ? servingsMultiplier(data.servings, shownServings) : null;

  const linesByPos = useMemo(
    () => new Map((data?.ingredients ?? []).map((line) => [line.pos, line])),
    [data],
  );
  const steps = useMemo(() => data?.steps ?? [], [data]);
  const atEquipment = position < 0;
  const step = atEquipment ? null : (steps[Math.min(position, steps.length - 1)] ?? null);

  const rendered = useMemo<{ text: string; annotated: boolean; marks: CookMark[]; timers: ReturnType<typeof stepTimers> } | null>(() => {
    if (!step) {
      return null;
    }
    if (step.text_annotated === null) {
      const parsed = parseCookTimers(step.text);
      return {
        text: step.text,
        annotated: false,
        marks: parsed.map((match) => ({ start: match.start, end: match.end, badge: "", timer: true })),
        timers: parsed,
      };
    }
    const built = cookStepMarks(step, linesByPos, factor);
    return { ...built, timers: stepTimers(step) };
  }, [step, linesByPos, factor]);

  const segments: CookSegment[] = useMemo(
    () => (rendered ? splitAnnotated(rendered.text, rendered.marks) : []),
    [rendered],
  );

  function startTimer(match: { seconds: number; label: string }) {
    // The first tap unlocks the sound; without it the end signal blinks.
    if (!audioRef.current) {
      audioRef.current = createCookAudio();
    }
    host.haptic("selection");
    const id = idRef.current;
    idRef.current += 1;
    setTimers((current) => [...current, { id, label: match.label, seconds: match.seconds, endsAt: Date.now() + match.seconds * 1000, fired: false }]);
    void keepTimer(id, data ? `${data.title}: ${match.label}` : match.label, match.seconds);
    if (noPhone && !alarmAsked.current) {
      alarmAsked.current = true;
      setAlarmOpen(true);
    }
  }

  async function keepTimer(id: number, label: string, seconds: number) {
    try {
      const saved = await startServerTimer.mutateAsync({ params: { path: { id: workspaceId } }, body: { label, seconds } });
      if (!saved) {
        return;
      }
      if (droppedEarly.current.has(id)) {
        cancelSaved(saved.id);
        return;
      }
      setTimers((current) =>
        current
          // The list may have delivered it before this answer.
          .filter((timer) => timer.id === id || timer.serverId !== saved.id)
          .map((timer) => (timer.id === id ? { ...timer, serverId: saved.id } : timer)),
      );
    } catch {
      // Offline: the timer still runs on this screen.
    }
  }

  function stopTimer(timer: CookTimer) {
    setTimers((current) => current.filter((candidate) => candidate.id !== timer.id));
    if (timer.serverId) {
      cancelSaved(timer.serverId);
    } else {
      droppedEarly.current.add(timer.id);
    }
  }

  function cancelSaved(serverId: string) {
    stopped.current.add(serverId);
    void Promise.resolve(cancelServerTimer.mutateAsync({ params: { path: { id: workspaceId, timer_id: serverId } } })).catch(() => undefined);
  }

  function changeFont(delta: number) {
    setFontSize((current) => {
      const next = clampCookFont(current + delta);
      saveCookFont(next);
      return next;
    });
  }

  // A new step starts at the top of its scroll container.
  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = 0;
    }
  }, [position]);

  // The last step, once per cooking.
  const lastStepSeen = useRef(false);
  useEffect(() => {
    if (!lastStepSeen.current && steps.length > 0 && position === steps.length - 1) {
      lastStepSeen.current = true;
      kubiReact("celebrate");
    }
  }, [position, steps.length]);

  const canPrev = position > -1;
  const canNext = step !== null && position < steps.length - 1;
  const progress = atEquipment ? "Посуда" : `Шаг ${position + 1} из ${steps.length}`;

  // Rendered next to the app: a layer of the screen below must never cover it.
  return createPortal(
    <div className={`food-cook${flash ? " food-cook--flash" : ""}`} role="dialog" aria-modal="true" aria-label={data ? `Готовим: ${data.title}` : "Готовим"}>
      <header className="food-cook__head">
        <button type="button" className="food-cook__btn" aria-label="Выйти из готовки" onClick={onClose}>
          <span aria-hidden="true">×</span>
        </button>
        <h2 className="food-cook__title">{data?.title ?? "Готовим"}</h2>
        <span className="food-cook__fonts" role="group" aria-label="Размер шрифта">
          <button type="button" className="food-cook__btn" aria-label="Меньше шрифт" disabled={fontSize <= 16} onClick={() => changeFont(-2)}>
            <span aria-hidden="true">A−</span>
          </button>
          <button type="button" className="food-cook__btn" aria-label="Больше шрифт" disabled={fontSize >= 32} onClick={() => changeFont(2)}>
            <span aria-hidden="true">A+</span>
          </button>
        </span>
      </header>

      {wake !== "on" && (
        <p className="food-cook__banner" role="status">
          Экран может погаснуть: браузер не удерживает экран включённым.
        </p>
      )}

      {card.isPending && !data && (
        <p className="food-cook__state" role="status">
          Открываем рецепт…
        </p>
      )}
      {card.isError && !data && (
        <div className="food-cook__state">
          <Notice tone="error">
            <span>Не удалось открыть рецепт: {describeApiError(card.error)}</span>
            <Button onClick={() => void card.refetch()}>
              Повторить
            </Button>
          </Notice>
        </div>
      )}
      {card.isError && data && (
        <p className="food-cook__banner" role="status">
          Без сети: показан сохранённый рецепт.
        </p>
      )}

      {data && (
        <>
          <div className="food-cook__segments" aria-hidden="true">
            {steps.map((item, index) => (
              <i key={item.pos} className={!atEquipment && index <= position ? "food-cook__segment food-cook__segment--on" : "food-cook__segment"} />
            ))}
          </div>
          <div className="food-cook__status">
            <Kubi app="food" mood="cook" fill={steps.length > 0 && !atEquipment ? (position + 1) / steps.length : 0.3} size={56} />
            <p className="food-cook__progress" aria-live="polite">
              {progress}
            </p>
          </div>

          <div className="food-cook__serv" role="group" aria-label="Порции">
            <button type="button" className="food-cook__btn" aria-label="Меньше порций" disabled={shownServings <= 1} onClick={() => setServings(shownServings - 1)}>
              <span aria-hidden="true">−</span>
            </button>
            <output className="food-cook__servval" aria-live="polite" aria-label={`Порций: ${shownServings}`}>
              {formatNum(shownServings)}
            </output>
            <button type="button" className="food-cook__btn" aria-label="Больше порций" disabled={shownServings >= 12} onClick={() => setServings(shownServings + 1)}>
              <span aria-hidden="true">+</span>
            </button>
          </div>

          <div className="food-cook__stage">
            <div className="food-cook__scroll" ref={scrollRef}>
            <div className="food-cook__text" style={{ ["--cfs" as string]: `${fontSize}px` }}>
              {atEquipment ? (
                <section aria-label="Посуда">
                  <h3 className="food-cook__sub">Посуда</h3>
                  {data.equipment.length === 0 ? (
                    <p>Особая посуда не нужна.</p>
                  ) : (
                    <ul className="food-cook__equip">
                      {data.equipment.map((code) => (
                        <li key={code} className={data.missing_equipment.includes(code) ? "food-cook__equipmiss" : undefined}>
                          {equipmentLabel(code)}
                          {data.missing_equipment.includes(code) ? " (нет дома)" : ""}
                        </li>
                      ))}
                    </ul>
                  )}
                  <p className="food-cook__hint">Дальше — шаги; листайте тапом по правому краю.</p>
                </section>
              ) : (
                step && (
                  <section aria-label={`Шаг ${position + 1}`}>
                    {/* A photo-only step has no text: no empty paragraph and no
                        portions hint, only its photo below. */}
                    {step.text.trim() !== "" && (
                      <>
                        <p>
                          {segments.map((part, index) =>
                            part.badge !== null ? (
                              <span key={index} className="food-cook__qty">
                                {part.badge}
                              </span>
                            ) : part.timer ? (
                              <span key={index} className="food-cook__time">
                                {part.text}
                              </span>
                            ) : (
                              <span key={index}>{part.text}</span>
                            ),
                          )}
                        </p>
                        {!rendered?.annotated && multiplier !== null && (
                          <p className="food-cook__hint">Количества в шаге — на {formatNum(data.base_servings)} порций ({multiplier}).</p>
                        )}
                      </>
                    )}
                    {step.image_proxy_url && (
                      <img className="food-cook__photo" src={step.image_proxy_url} alt="" loading="lazy" onError={(event) => {
                        event.currentTarget.style.display = "none";
                      }} />
                    )}
                    {(rendered?.timers.length ?? 0) > 0 && (
                      <div className="food-cook__timers" role="group" aria-label="Таймеры шага">
                        {rendered?.timers.map((timer, index) => (
                          <button
                            key={`${timer.start}-${timer.seconds}-${index}`}
                            type="button"
                            className="food-cook__timerbtn"
                            aria-label={`Запустить таймер: ${describeCookTimer(timer.seconds)}`}
                            onClick={() => startTimer(timer)}
                          >
                            Таймер: {describeCookTimer(timer.seconds)}
                          </button>
                        ))}
                      </div>
                    )}
                  </section>
                )
              )}
            </div>
            </div>
            <button
              type="button"
              className="food-cook__zone food-cook__zone--prev"
              aria-label="Назад"
              disabled={!canPrev}
              onClick={() => setPosition((current) => Math.max(-1, current - 1))}
            />
            <button
              type="button"
              className="food-cook__zone food-cook__zone--next"
              aria-label="Вперёд"
              disabled={!canNext && !atEquipment}
              onClick={() => setPosition((current) => Math.min(steps.length - 1, current + 1))}
            />
          </div>

          {timerAlert && (
            <span className="cv-sr-only" role="alert">
              {timerAlert}
            </span>
          )}
          {timers.length > 0 && (
            <ul className="food-cook__active" aria-label="Запущенные таймеры">
              {timers.map((timer) => {
                const left = remainingSeconds(timer.endsAt, now);
                return (
                  <li key={timer.id} className={timer.fired ? "food-cook__fire" : undefined}>
                    <span className="food-cook__tlabel">{timer.label}</span>
                    <b className="food-cook__tleft">{timer.fired ? rungLabel(timer.endsAt, now) : formatCountdown(left)}</b>
                    <button
                      type="button"
                      className="food-cook__tbtn"
                      aria-label={timer.fired ? `Отключить таймер: ${timer.label}` : `Остановить таймер: ${timer.label}`}
                      onClick={() => stopTimer(timer)}
                    >
                      {timer.fired ? "Отключить" : "Стоп"}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}

          {timers.length > 0 && noPhone && (
            <p className="food-cook__banner">
              <Button onClick={() => setAlarmOpen(true)}>
                Выбрать свой телефон
              </Button>
            </p>
          )}

          <div className="food-cook__dock">
            <button type="button" className="food-cook__btn" aria-label="Предыдущий шаг" disabled={!canPrev} onClick={() => setPosition((current) => Math.max(-1, current - 1))}>
              <span aria-hidden="true">←</span>
            </button>
            <button type="button" className="food-cook__btn" aria-label="Ингредиенты" onClick={() => setIngredientsOpen(true)}>
              <span aria-hidden="true">☰</span>
            </button>
            {entry ? (
              <span className="food-cook__donewrap">
                <Button variant="primary" big block disabled={!online} onClick={() => setFlow("writeoff")}>
                  Приготовили
                </Button>
                {!online && <span className="food-cook__offline">Нужна сеть</span>}
              </span>
            ) : rated ? null : (
              <span className="food-cook__donewrap">
                <Button variant="primary" big block disabled={!online} onClick={() => setRated(true)}>
                  Приготовили
                </Button>
                {!online && <span className="food-cook__offline">Нужна сеть</span>}
              </span>
            )}
            <button
              type="button"
              className="food-cook__btn"
              aria-label="Следующий шаг"
              disabled={!canNext && !atEquipment}
              onClick={() => setPosition((current) => Math.min(steps.length - 1, current + 1))}
            >
              <span aria-hidden="true">→</span>
            </button>
          </div>

          {!entry && rated && <CookFeedback workspaceId={workspaceId} recipe={data} />}
        </>
      )}

      {ingredientsOpen && data && (
        <Sheet title="Ингредиенты" onClose={() => setIngredientsOpen(false)}>
          <div className="food-inset">
            <ul className="kb-rows" aria-label="Ингредиенты на выбранные порции">
              {data.ingredients.map((line) => (
                <li key={line.pos} className="kb-row">
                  <span className="kb-row__lead">
                    <FillRing fill={HAVE_FILL[line.have]} label={`Дома: ${haveLabel(line.have)}`} />
                  </span>
                  <span className="kb-row__main">
                    <span className="kb-row__title kb-row__title--wrap">{line.ingredient_name ?? line.raw}</span>
                  </span>
                  <span className="kb-row__value">{scaleIngredient(line, factor).display}</span>
                </li>
              ))}
            </ul>
          </div>
        </Sheet>
      )}

      {alarmOpen && (
        <Sheet title="Какой у вас телефон?" onClose={() => setAlarmOpen(false)}>
          <TimerAlarmSettings workspaceId={workspaceId} />
        </Sheet>
      )}

      {flow === "writeoff" && entry && (
        <CookedDialog workspaceId={workspaceId} entry={entry} onClose={() => setFlow("idle")} onCooked={() => setFlow("rate")} />
      )}
      {flow === "rate" && entry?.recipe_id && (
        <RatingDialog workspaceId={workspaceId} recipeId={entry.recipe_id} title={entry.title} onClose={() => setFlow("idle")} />
      )}
    </div>,
    document.body,
  );
}
