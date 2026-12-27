import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";

import type { HealthBucket, HealthMetric, HealthPoint, HealthSeries } from "../../api/client";
import { Button, Segmented } from "../../ui/controls";
import { useMedia, WIDE_QUERY } from "../../ui/HeroHeader";
import {
  bucketOf,
  chunksOf,
  clampView,
  DAY,
  isPeriod,
  nearestPoint,
  panView,
  PERIODS,
  pointTime,
  rangeLabel,
  scaleOf,
  ticksOf,
  timeTicks,
  zoomView,
  type Limits,
  type View,
} from "./chart";
import { useHealthSeries } from "./data";
import { dateLabel, digitsOf, LINES, lineLabel, number, readingsCount, timeLabel } from "./format";

const LEFT = 30;
const TOP = 10;
const AXIS = 24;
/** A finger moved this far is dragging, not pointing. */
const TAP = 6;

const prefersStill = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * The chart of a diary, moved like a stock chart: one finger or the mouse
 * scrolls the time, two fingers change the period, and pieces of the history
 * are loaded as they come into sight. Everything is also done by buttons and
 * keys. `request` is a period to show; `onSettle` tells the period the chart
 * has stopped at.
 */
export function HealthChart({
  ownerId,
  metric,
  history,
  limits,
  request,
  onSettle,
}: {
  ownerId: string;
  metric: HealthMetric;
  /** The whole history by months: thresholds, the axis and the overview. */
  history: HealthSeries;
  limits: Limits;
  request: View;
  onSettle: (view: View) => void;
}) {
  const wide = useMedia(WIDE_QUERY);
  const clip = `health-clip-${metric}`;
  const box = useRef<HTMLDivElement>(null);
  const plot = useRef<SVGSVGElement>(null);
  const [width, setWidth] = useState(326);
  const height = wide ? 300 : 240;
  const right = width - (history.thresholds.length > 0 ? 34 : 12);
  const bottom = height - AXIS;

  // The position lives in a ref and is drawn once per frame.
  const live = useRef(clampView(request, limits));
  const [view, setView] = useState(live.current);
  const frame = useRef(0);
  const glide = useRef(0);
  const [picked, setPicked] = useState<HealthPoint | null>(null);

  const move = (next: View) => {
    live.current = clampView(next, limits);
    if (!frame.current) {
      frame.current = requestAnimationFrame(() => {
        frame.current = 0;
        setView(live.current);
      });
    }
  };
  const stopGlide = () => {
    cancelAnimationFrame(glide.current);
    glide.current = 0;
  };
  const show = (next: View) => {
    stopGlide();
    setPicked(null);
    move(next);
  };
  const pan = (share: number) => show(panView(live.current, share * (live.current.end - live.current.start), limits));
  const zoom = (factor: number, anchor = 0.5) => show(zoomView(live.current, factor, anchor, limits));

  useEffect(() => {
    live.current = clampView(request, limits);
    setView(live.current);
    setPicked(null);
  }, [request, limits]);

  useEffect(
    () => () => {
      cancelAnimationFrame(frame.current);
      cancelAnimationFrame(glide.current);
      frame.current = 0;
    },
    [],
  );

  const settle = useRef(onSettle);
  settle.current = onSettle;
  useEffect(() => {
    const timer = window.setTimeout(() => settle.current(view), 300);
    return () => window.clearTimeout(timer);
  }, [view]);

  useEffect(() => {
    const element = box.current;
    if (!element || typeof ResizeObserver !== "function") {
      return;
    }
    const observer = new ResizeObserver(() => element.clientWidth > 0 && setWidth(element.clientWidth));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  const bucket = bucketOf(view);
  const chunks = chunksOf(view, limits);
  const loaded = useHealthSeries(ownerId, metric, bucket, chunks);
  const failed = loaded.filter((query) => query.isError);
  const points = loaded.flatMap((query) => query.data?.points ?? []);

  const scale = useMemo(() => scaleOf(metric, history.points), [metric, history.points]);
  const x = (at: number) => LEFT + ((at - view.start) / (view.end - view.start)) * (right - LEFT);
  const y = (value: number) => bottom - ((value - scale.min) / (scale.max - scale.min)) * (bottom - TOP);
  const now = Date.now();
  const lines = LINES[metric];
  const present = lines.filter((line) => history.points.some((point) => point.values[line.key]));

  /* Pointers. Two of them pinch, one drags; a short touch points at a reading. */
  const pointers = useRef(new Map<number, number>());
  const travelled = useRef(0);
  const speed = useRef<{ at: number; x: number }[]>([]);

  const shareAt = (clientX: number) => {
    const rect = plot.current?.getBoundingClientRect();
    return rect ? (clientX - rect.left - LEFT) / Math.max(1, right - LEFT) : 0;
  };
  const point = (clientX: number) => {
    const span = live.current.end - live.current.start;
    const at = live.current.start + shareAt(clientX) * span;
    const width = { raw: 0, day: DAY, week: 7 * DAY, month: 30 * DAY }[bucket];
    setPicked(nearestPoint(points, bucket, at, Math.max(width, span * 0.06), Date.now()));
  };

  function onPointerDown(event: PointerEvent<SVGSVGElement>) {
    if (event.button > 0) {
      return;
    }
    stopGlide();
    event.currentTarget.setPointerCapture?.(event.pointerId);
    pointers.current.set(event.pointerId, event.clientX);
    travelled.current = pointers.current.size > 1 ? Infinity : 0;
    speed.current = [];
  }

  function onPointerMove(event: PointerEvent<SVGSVGElement>) {
    if (!pointers.current.has(event.pointerId)) {
      if (event.pointerType === "mouse") {
        point(event.clientX);
      }
      return;
    }
    const before = [...pointers.current.values()].map(shareAt);
    const last = pointers.current.get(event.pointerId) ?? event.clientX;
    pointers.current.set(event.pointerId, event.clientX);
    const after = [...pointers.current.values()].map(shareAt);
    const span = live.current.end - live.current.start;
    if (after.length === 1) {
      travelled.current += Math.abs(event.clientX - last);
      if (travelled.current < TAP) {
        return;
      }
      setPicked(null);
      speed.current = [...speed.current, { at: event.timeStamp, x: event.clientX }].filter((item) => event.timeStamp - item.at < 90);
      move(panView(live.current, -(after[0] - before[0]) * span, limits));
      return;
    }
    const gap = (shares: number[]) => Math.max(0.04, Math.abs(shares[0] - shares[1]));
    const middle = (shares: number[]) => (shares[0] + shares[1]) / 2;
    const shifted = panView(live.current, -(middle(after) - middle(before)) * span, limits);
    move(zoomView(shifted, gap(before) / gap(after), middle(after), limits));
  }

  function onPointerUp(event: PointerEvent<SVGSVGElement>) {
    if (!pointers.current.delete(event.pointerId)) {
      return;
    }
    if (travelled.current < TAP) {
      point(event.clientX);
      return;
    }
    const [first, last] = [speed.current[0], speed.current[speed.current.length - 1]];
    if (pointers.current.size > 0 || !first || last.at - first.at < 10 || event.timeStamp - last.at > 60 || prefersStill()) {
      return;
    }
    // Shares of the view per millisecond, fading like a page does.
    let velocity = -(last.x - first.x) / Math.max(1, right - LEFT) / (last.at - first.at);
    let time = performance.now();
    const step = (at: number) => {
      const passed = Math.min(40, at - time);
      time = at;
      const span = live.current.end - live.current.start;
      const start = live.current.start;
      move(panView(live.current, velocity * passed * span, limits));
      velocity *= Math.exp(-passed / 260);
      glide.current = Math.abs(velocity) > 0.00005 && live.current.start !== start ? requestAnimationFrame(step) : 0;
    };
    glide.current = requestAnimationFrame(step);
  }

  // The wheel and the second finger must be stoppable, which React's own listeners are not.
  const wheel = useRef<(event: WheelEvent) => void>(() => {});
  wheel.current = (event) => {
    if (event.ctrlKey) {
      event.preventDefault();
      zoom(Math.exp(event.deltaY * 0.004), shareAt(event.clientX));
    } else if (event.shiftKey || Math.abs(event.deltaX) > Math.abs(event.deltaY)) {
      event.preventDefault();
      pan((event.deltaX || event.deltaY) / Math.max(1, right - LEFT));
    }
  };
  useEffect(() => {
    const element = plot.current;
    if (!element) {
      return;
    }
    const onWheel = (event: WheelEvent) => wheel.current(event);
    const onTouch = (event: TouchEvent) => {
      if (event.touches.length > 1 && event.cancelable) {
        event.preventDefault();
      }
    };
    element.addEventListener("wheel", onWheel, { passive: false });
    element.addEventListener("touchstart", onTouch, { passive: false });
    element.addEventListener("touchmove", onTouch, { passive: false });
    return () => {
      element.removeEventListener("wheel", onWheel);
      element.removeEventListener("touchstart", onTouch);
      element.removeEventListener("touchmove", onTouch);
    };
  }, []);

  function onKeyDown(event: KeyboardEvent) {
    if (event.ctrlKey || event.metaKey || event.altKey) {
      return;
    }
    const act = {
      ArrowLeft: () => pan(-0.25),
      ArrowRight: () => pan(0.25),
      "+": () => zoom(0.7),
      "=": () => zoom(0.7),
      "-": () => zoom(1 / 0.7),
    }[event.key];
    if (act) {
      event.preventDefault();
      act();
    }
  }

  // A line is not drawn across a piece that has not come yet.
  const runs = (key: string) => {
    const out: HealthPoint[][] = [[]];
    for (const query of loaded) {
      if (query.data) {
        out[out.length - 1].push(...query.data.points.filter((item) => item.values[key]));
      } else {
        out.push([]);
      }
    }
    return out.filter((run) => run.length > 0);
  };
  const at = (item: HealthPoint) => x(pointTime(item, bucket, now));
  const dots = bucket === "raw" || points.length <= 40;
  const empty = loaded.every((query) => query.isSuccess) && !points.some((item) => at(item) >= LEFT - 1 && at(item) <= right + 1);
  const period = PERIODS.find((item) => isPeriod(view, item.days, limits));

  return (
    <div className="health-chart">
      <div className="health-chart__head">
        <strong>{rangeLabel(view)}</strong>
        <ul className="health-legend" aria-label="Линии">
          {(present.length > 0 ? present : lines).map((line) => (
            <li key={line.key}>
              <i className={`health-line--${line.key}`} aria-hidden="true" />
              {line.label}
            </li>
          ))}
        </ul>
      </div>
      <div
        ref={box}
        className="health-chart__box"
        role="group"
        tabIndex={0}
        aria-label={`График, ${rangeLabel(view)}. Стрелки листают, плюс и минус меняют период. Сами замеры есть в списке ниже`}
        onKeyDown={onKeyDown}
      >
        <svg
          ref={plot}
          width={width}
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          aria-hidden="true"
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={(event) => pointers.current.delete(event.pointerId)}
          onPointerLeave={(event) => event.pointerType === "mouse" && setPicked(null)}
        >
          <clipPath id={clip}>
            <rect x={LEFT - 4} y={0} width={right - LEFT + 9} height={height} />
          </clipPath>
          {ticksOf(scale).map((tick) => (
            <g key={tick}>
              <line className="health-grid" x1={LEFT} x2={right} y1={y(tick)} y2={y(tick)} />
              <text x={LEFT - 6} y={y(tick) + 4} textAnchor="end">
                {tick}
              </text>
            </g>
          ))}
          <g clipPath={`url(#${clip})`}>
            {chunks.map((chunk, index) => {
              if (loaded[index]?.data) {
                return null;
              }
              const from = Math.max(LEFT, x(chunk.from ?? view.start));
              const to = Math.min(right, x(chunk.to ?? view.end));
              return (
                to > from && (
                  <g key={chunk.from ?? "all"}>
                    <rect className="health-gap" x={from} y={TOP} width={to - from} height={bottom - TOP} />
                    {to - from > 90 && (
                      <text x={(from + to) / 2} y={(TOP + bottom) / 2} textAnchor="middle">
                        {loaded[index]?.isError ? "Не загрузилось" : "Загружаю…"}
                      </text>
                    )}
                  </g>
                )
              );
            })}
            {timeTicks(view, Math.max(3, Math.floor((right - LEFT) / 62)))
              .filter((tick) => x(tick.at) > LEFT + 18 && x(tick.at) < right - 18)
              .map((tick) => (
                <text key={tick.at} x={x(tick.at)} y={height - 6} textAnchor="middle">
                  {tick.label}
                </text>
              ))}
          </g>
          {history.thresholds.map((limit) => (
            <g key={`${limit.line}-${limit.value}`} className={`health-line--${limit.line}`}>
              <line className="health-limit" x1={LEFT} x2={right} y1={y(limit.value)} y2={y(limit.value)} />
              <text x={right + 5} y={y(limit.value) + 4}>
                {number(limit.value, Number.isInteger(limit.value) ? 0 : 1)}
              </text>
            </g>
          ))}
          <g clipPath={`url(#${clip})`}>
            {picked && <line className="health-cursor" x1={at(picked)} x2={at(picked)} y1={TOP} y2={bottom} />}
            {lines.map((line) => (
              <g key={line.key} className={`health-line--${line.key}`}>
                {runs(line.key).map((run, index) => (
                  <g key={index}>
                    {(bucket === "week" || bucket === "month") && line.key !== "other" && (
                      <polygon
                        className="health-band"
                        points={[
                          ...run.map((item) => `${at(item)},${y(item.values[line.key].max)}`),
                          ...[...run].reverse().map((item) => `${at(item)},${y(item.values[line.key].min)}`),
                        ].join(" ")}
                      />
                    )}
                    {line.key !== "other" && (
                      <polyline className="health-stroke" points={run.map((item) => `${at(item)},${y(item.values[line.key].avg)}`).join(" ")} />
                    )}
                    {(dots || line.key === "other" || run.length === 1) &&
                      run.map((item) => (
                        <circle
                          key={item.reading?.id ?? item.at}
                          className="health-dot"
                          cx={at(item)}
                          cy={y(item.values[line.key].avg)}
                          r={item === picked ? 6 : 4}
                        />
                      ))}
                  </g>
                ))}
              </g>
            ))}
          </g>
          {empty && (
            <text className="health-empty" x={(LEFT + right) / 2} y={(TOP + bottom) / 2} textAnchor="middle">
              В этом периоде замеров нет
            </text>
          )}
        </svg>
      </div>
      <div className="health-chart__tip">
        <p>{picked ? <Picked metric={metric} point={picked} bucket={bucket} /> : hint(history, bucket, wide)}</p>
        {view.end < limits.max && (
          <Button size="s" onClick={() => show({ start: limits.max - (view.end - view.start), end: limits.max })}>
            К сегодня
          </Button>
        )}
      </div>
      {failed.length > 0 && (
        <p className="health-chart__error" role="alert">
          <span>Часть графика не загрузилась.</span>
          <button type="button" className="kb-link" onClick={() => failed.forEach((query) => void query.refetch())}>
            Повторить
          </button>
        </p>
      )}
      {wide && limits.max - limits.min > 31 * DAY && <Overview metric={metric} history={history} limits={limits} view={view} width={width} onMove={show} />}
      <div className="health-chart__tools">
        <Segmented
          label="Период"
          value={period?.label ?? ""}
          options={PERIODS.map(({ label }) => ({ value: label, label }))}
          onChange={(label) => {
            const days = PERIODS.find((item) => item.label === label)?.days ?? Infinity;
            const { end } = live.current;
            show(days === Infinity ? { start: limits.min, end: limits.max } : { start: end - days * DAY, end });
          }}
        />
        {wide && (
          <div className="health-chart__buttons">
            <Button size="s" aria-label="Раньше" disabled={view.start <= limits.min} onClick={() => pan(-0.8)}>
              ‹
            </Button>
            <Button size="s" aria-label="Позже" disabled={view.end >= limits.max} onClick={() => pan(0.8)}>
              ›
            </Button>
            <Button size="s" aria-label="Больший период" disabled={view.end - view.start >= limits.max - limits.min} onClick={() => zoom(1 / 0.6)}>
              −
            </Button>
            <Button size="s" aria-label="Меньший период" onClick={() => zoom(0.6)}>
              +
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}

/** What is drawn, while nothing is pointed at. */
function hint({ thresholds }: HealthSeries, bucket: HealthBucket, wide: boolean): string {
  const limits = thresholds.length > 0 ? ", пунктир — порог для неё" : "";
  const what = {
    raw: `Точка — один замер${thresholds.length > 0 ? ", пунктир — порог для линии того же цвета" : ""}.`,
    day: `Линия — среднее за день${limits}.`,
    week: "Линия — среднее за неделю, полоса — от минимума до максимума.",
    month: "Линия — среднее за месяц, полоса — от минимума до максимума.",
  }[bucket];
  return `${what} ${wide ? "Тяните график мышью." : "Листайте пальцем, масштаб — двумя."}`;
}

/** The value under the finger in words. */
function Picked({ metric, point, bucket }: { metric: HealthMetric; point: HealthPoint; bucket: HealthBucket }) {
  const digits = digitsOf(metric);
  const date = new Date(point.at);
  const { reading } = point;
  if (reading) {
    const value = metric === "pressure" ? `${reading.systolic}/${reading.diastolic}` : number(Object.values(point.values)[0]?.avg ?? 0, digits);
    const extra = [
      metric === "pressure" && reading.pulse ? `пульс ${reading.pulse}` : "",
      metric === "glucose" ? lineLabel("glucose", reading.glucose_when ?? "other").toLowerCase() : "",
      metric === "pulse" ? (reading.pulse_note ?? "") : reading.assessment.title.toLowerCase(),
    ].filter(Boolean);
    return (
      <>
        <b>{value}</b> {extra.join(", ")}
        <br />
        {dateLabel(date)}, {timeLabel(date)}
      </>
    );
  }
  const names = { raw: "", day: dateLabel(date), week: `Неделя с ${dateLabel(date)}`, month: date.toLocaleDateString("ru-RU", { month: "long", year: "numeric" }).replace(" г.", "") };
  return (
    <>
      {LINES[metric]
        .filter((line) => point.values[line.key])
        .map((line) => {
          const { avg, min, max, count } = point.values[line.key];
          return `${line.label} ${number(avg, digits)}${count > 1 ? ` (от ${number(min, digits)} до ${number(max, digits)})` : ""}`;
        })
        .join(" · ")}
      <br />
      {names[bucket]}, {readingsCount(point.count)}
    </>
  );
}

/** The whole history under the chart: the window is dragged, its edges change the period. */
function Overview({
  metric,
  history,
  limits,
  view,
  width,
  onMove,
}: {
  metric: HealthMetric;
  history: HealthSeries;
  limits: Limits;
  view: View;
  width: number;
  onMove: (view: View) => void;
}) {
  const PAD = 8;
  const H = 52;
  const svg = useRef<SVGSVGElement>(null);
  const drag = useRef<{ part: "from" | "to" | "whole"; at: number; view: View } | null>(null);
  const key = LINES[metric][0].key;
  const shown = history.points.filter((point) => point.values[key]);
  const scale = scaleOf(metric, history.points);
  const whole = limits.max - limits.min;
  const x = (at: number) => PAD + ((at - limits.min) / whole) * (width - PAD * 2);
  const timeAt = (clientX: number) => limits.min + ((clientX - (svg.current?.getBoundingClientRect().left ?? 0) - PAD) / (width - PAD * 2)) * whole;
  const [from, to] = [x(view.start), x(view.end)];

  function onDown(event: PointerEvent<SVGSVGElement>) {
    event.currentTarget.setPointerCapture?.(event.pointerId);
    const at = timeAt(event.clientX);
    const reach = (12 / (width - PAD * 2)) * whole;
    const [toStart, toEnd] = [Math.abs(at - view.start), Math.abs(at - view.end)];
    const part = Math.min(toStart, toEnd) > reach ? "whole" : toStart < toEnd ? "from" : "to";
    let start = view;
    if (part === "whole" && (at < view.start || at > view.end)) {
      const half = (view.end - view.start) / 2;
      start = clampView({ start: at - half, end: at + half }, limits);
      onMove(start);
    }
    drag.current = { part, at, view: start };
  }

  function onDrag(event: PointerEvent<SVGSVGElement>) {
    if (!drag.current) {
      return;
    }
    const { part, at, view: initial } = drag.current;
    const by = timeAt(event.clientX) - at;
    if (part === "whole") {
      onMove(panView(initial, by, limits));
    } else if (part === "from") {
      onMove({ start: Math.max(limits.min, Math.min(initial.start + by, initial.end - 3 * DAY)), end: initial.end });
    } else {
      onMove({ start: initial.start, end: Math.min(limits.max, Math.max(initial.end + by, initial.start + 3 * DAY)) });
    }
  }

  const stop = () => {
    drag.current = null;
  };
  return (
    <svg
      ref={svg}
      className="health-overview"
      width={width}
      height={H}
      viewBox={`0 0 ${width} ${H}`}
      aria-hidden="true"
      onPointerDown={onDown}
      onPointerMove={onDrag}
      onPointerUp={stop}
      onPointerCancel={stop}
    >
      <rect className="health-overview__back" x={PAD} y={2} width={width - PAD * 2} height={H - 4} rx={10} />
      <polyline
        points={shown
          .map((point) => `${x(Math.max(limits.min, pointTime(point, "month", limits.max)))},${H - 8 - ((point.values[key].avg - scale.min) / (scale.max - scale.min)) * (H - 16)}`)
          .join(" ")}
      />
      <rect className="health-overview__window" x={from} y={2} width={Math.max(4, to - from)} height={H - 4} rx={6} />
      {[from, to].map((edge, index) => (
        <rect key={index} className="health-overview__edge" x={edge - 4} y={15} width={8} height={22} rx={4} />
      ))}
    </svg>
  );
}
