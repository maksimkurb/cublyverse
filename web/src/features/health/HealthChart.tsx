import { Fragment, useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";

import type { HealthBucket, HealthMetric, HealthPoint, HealthSeries } from "../../api/client";
import { Button, Segmented } from "../../ui/controls";
import { useMedia, WIDE_QUERY } from "../../ui/media";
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
  zoneAt,
  zoomView,
  type Limits,
  type LineZone,
  type View,
} from "./chart";
import { useHealthSeries } from "./data";
import { dateLabel, digitsOf, LINES, lineLabel, number, readingsCount, timeLabel } from "./format";

const LEFT = 30;
const TOP = 10;
const AXIS = 24;
/** A finger moved this far is dragging, not pointing. */
const TAP = 6;
/** A finger resting this long, in milliseconds, takes the cursor instead of the time. */
const HOLD = 220;
/** A drag that starts this close to the cursor moves it at once. */
const GRAB = 22;

/** The pulse under the pressure: its line, the space for its title and its height. */
const PULSE = LINES.pulse[0];
const PULSE_TOP = 40;
const PULSE_HEIGHT = 48;
/** Two round numbers are enough for the axis of so low a strip. */
const PULSE_TICKS = [60, 100];

const prefersStill = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * The chart of a diary, moved like a stock chart: one finger or the mouse
 * scrolls the time, a finger held first moves the cursor over the readings, two
 * fingers change the period, and pieces of the history are loaded as they come
 * into sight. Everything is also done by buttons and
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
  const zonesOf = (key: string) => history.zones.filter((zone) => zone.line === key);
  // Where the zones begin is where the dashes go: the colour changes at them.
  const dashes = history.zones.length > 0 ? history.zones.filter((zone) => zone.zone === "yellow").map(({ line, from }) => ({ line, value: from })) : history.thresholds;
  const right = width - (dashes.length > 0 ? 34 : 12);
  const bottom = (wide ? 300 : 240) - AXIS;
  const withPulse = metric === "pressure" && history.points.some((point) => point.values.pulse);
  const floor = withPulse ? bottom + PULSE_TOP + PULSE_HEIGHT : bottom;
  const height = floor + AXIS;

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
  const pulseScale = useMemo(() => scaleOf("pulse", history.points), [history.points]);
  const pulseY = (value: number) => floor - ((value - pulseScale.min) / (pulseScale.max - pulseScale.min)) * PULSE_HEIGHT;
  const now = Date.now();
  const lines = LINES[metric];
  const present = lines.filter((line) => history.points.some((point) => point.values[line.key]));

  /*
   * Pointers. Two of them pinch, one drags; a short touch points at a reading,
   * and a held one leads the cursor from reading to reading.
   */
  const pointers = useRef(new Map<number, number>());
  const travelled = useRef(0);
  const speed = useRef<{ at: number; x: number }[]>([]);
  const holding = useRef(0);
  const leading = useRef(false);
  const grabbed = useRef(false);
  const release = () => {
    window.clearTimeout(holding.current);
    leading.current = false;
    grabbed.current = false;
  };
  useEffect(() => () => window.clearTimeout(holding.current), []);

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

  /** Moves the cursor to the reading in sight nearest to the finger, however far. */
  const lead = (clientX: number) => {
    leading.current = true;
    const { start, end } = live.current;
    const time = start + Math.min(1, Math.max(0, shareAt(clientX))) * (end - start);
    const now = Date.now();
    const seen = points.filter((item) => pointTime(item, bucket, now) >= start && pointTime(item, bucket, now) <= end);
    setPicked(nearestPoint(seen, bucket, time, Infinity, now));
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
    release();
    if (event.pointerType === "mouse" || pointers.current.size > 1) {
      return;
    }
    const { clientX } = event;
    const left = plot.current?.getBoundingClientRect().left ?? 0;
    if (picked && Math.abs(clientX - left - at(picked)) < GRAB) {
      // Not yet: a finger going up or down here still scrolls the page.
      grabbed.current = true;
    } else {
      holding.current = window.setTimeout(() => lead(clientX), HOLD);
    }
  }

  function onPointerMove(event: PointerEvent<SVGSVGElement>) {
    if (!pointers.current.has(event.pointerId)) {
      if (event.pointerType === "mouse") {
        point(event.clientX);
      }
      return;
    }
    if (leading.current) {
      pointers.current.set(event.pointerId, event.clientX);
      lead(event.clientX);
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
      window.clearTimeout(holding.current);
      if (grabbed.current) {
        lead(event.clientX);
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
    const led = leading.current;
    release();
    if (led) {
      // The cursor stays where the finger left it.
      lead(event.clientX);
      leading.current = false;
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
      // A held finger must not scroll the page when it strays up or down.
      if ((event.touches.length > 1 || leading.current) && event.cancelable) {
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
  const trace = (line: { key: string }, y: (value: number) => number) => {
    const zones = zonesOf(line.key);
    const paint = zones.length > 0 ? `url(#${clip}-${line.key})` : undefined;
    return (
      <g key={line.key} className={`health-line--${line.key}`}>
        {zones.length > 0 && <ZonePaint id={`${clip}-${line.key}`} zones={zones} y={y} top={TOP} bottom={bottom} />}
        {runs(line.key).map((run, index) => (
          <g key={index}>
            {(bucket === "week" || bucket === "month") && line.key !== "other" && (
              <polygon
                className="health-band"
                style={{ fill: paint }}
                points={[
                  ...run.map((item) => `${at(item)},${y(item.values[line.key].max)}`),
                  ...[...run].reverse().map((item) => `${at(item)},${y(item.values[line.key].min)}`),
                ].join(" ")}
              />
            )}
            {line.key !== "other" && (
              <polyline className="health-stroke" style={{ stroke: paint }} points={run.map((item) => `${at(item)},${y(item.values[line.key].avg)}`).join(" ")} />
            )}
            {(dots || line.key === "other" || run.length === 1) &&
              run.map((item) => {
                const value = item.values[line.key].avg;
                const key = item.reading?.id ?? item.at;
                const zone = zoneAt(zones, value);
                return line.key === PULSE.key ? (
                  <path key={key} className="health-dot" d={HEART} transform={`translate(${at(item)} ${y(value)}) scale(${item === picked ? 1.25 : 0.85})`} />
                ) : (
                  <circle key={key} className={`health-dot${zone ? ` health-zone--${zone}` : ""}`} cx={at(item)} cy={y(value)} r={item === picked ? 6 : 4} />
                );
              })}
          </g>
        ))}
      </g>
    );
  };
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
        {history.zones.length > 0 && (
          <ul className="health-legend" aria-label="Цвета выше порога">
            <li>
              <i className="health-zone--yellow" aria-hidden="true" />
              Повышенное
            </li>
            <li>
              <i className="health-zone--red" aria-hidden="true" />
              Высокое
            </li>
          </ul>
        )}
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
          onPointerCancel={(event) => {
            pointers.current.delete(event.pointerId);
            release();
          }}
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
                    <rect className="health-gap" x={from} y={TOP} width={to - from} height={floor - TOP} />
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
          {withPulse && (
            <g>
              <line className="health-grid" x1={0} x2={width} y1={bottom + 11} y2={bottom + 11} />
              <text className="health-strip" x={0} y={bottom + 29}>
                Пульс
              </text>
              {PULSE_TICKS.map((tick) => (
                <g key={tick}>
                  <line className="health-grid" x1={LEFT} x2={right} y1={pulseY(tick)} y2={pulseY(tick)} />
                  <text x={LEFT - 6} y={pulseY(tick) + 4} textAnchor="end">
                    {tick}
                  </text>
                </g>
              ))}
            </g>
          )}
          {dashes.map((limit) => (
            <g key={`${limit.line}-${limit.value}`} className={history.zones.length > 0 ? "health-zone--yellow" : `health-line--${limit.line}`}>
              <line className="health-limit" x1={LEFT} x2={right} y1={y(limit.value)} y2={y(limit.value)} />
              <text x={right + 5} y={y(limit.value) + 4}>
                {number(limit.value, Number.isInteger(limit.value) ? 0 : 1)}
              </text>
            </g>
          ))}
          <g clipPath={`url(#${clip})`}>
            {picked && <line className="health-cursor" x1={at(picked)} x2={at(picked)} y1={TOP} y2={floor} />}
            {lines.map((line) => trace(line, y))}
            {withPulse && trace(PULSE, pulseY)}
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
          <Button onClick={() => show({ start: limits.max - (view.end - view.start), end: limits.max })}>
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
            <Button aria-label="Раньше" disabled={view.start <= limits.min} onClick={() => pan(-0.8)}>
              <span className="health-chart__glyph">‹</span>
            </Button>
            <Button aria-label="Позже" disabled={view.end >= limits.max} onClick={() => pan(0.8)}>
              <span className="health-chart__glyph">›</span>
            </Button>
            <Button aria-label="Больший период" disabled={view.end - view.start >= limits.max - limits.min} onClick={() => zoom(1 / 0.6)}>
              <span className="health-chart__glyph">−</span>
            </Button>
            <Button aria-label="Меньший период" onClick={() => zoom(0.6)}>
              <span className="health-chart__glyph">+</span>
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}

/** A heart around the origin, about as large as a dot. */
const HEART = "M0 6C-9 0-7-7-3-6-1.2-5.6-.3-4.4 0-3.4.3-4.4 1.2-5.6 3-6 7-7 9 0 0 6Z";

/** The paint of a line that changes its colour at the exact height of a zone. */
function ZonePaint({ id, zones, y, top, bottom }: { id: string; zones: LineZone[]; y: (value: number) => number; top: number; bottom: number }) {
  // Half a unit lower, so a value equal to the border has the colour of its dot.
  const starts = zones.map((zone) => Math.min(1, Math.max(0, (bottom - y(zone.from - 0.5)) / (bottom - top))));
  const colours = ["var(--health-line)", ...zones.map((zone) => `var(--health-${zone.zone})`)];
  return (
    <linearGradient id={id} gradientUnits="userSpaceOnUse" x1={0} x2={0} y1={bottom} y2={top}>
      {colours.map((stopColor, index) => (
        <Fragment key={index}>
          <stop offset={starts[index - 1] ?? 0} style={{ stopColor }} />
          <stop offset={starts[index] ?? 1} style={{ stopColor }} />
        </Fragment>
      ))}
    </linearGradient>
  );
}

/** What is drawn, while nothing is pointed at. */
function hint({ thresholds, zones }: HealthSeries, bucket: HealthBucket, wide: boolean): string {
  const coloured = zones.length > 0;
  const limits = coloured ? ", выше пунктира — повышенное" : thresholds.length > 0 ? ", пунктир — порог для неё" : "";
  const what = {
    raw: `Точка — один замер${coloured ? limits : thresholds.length > 0 ? ", пунктир — порог для линии того же цвета" : ""}.`,
    day: `Линия — среднее за день${limits}.`,
    week: "Линия — среднее за неделю, полоса — от минимума до максимума.",
    month: "Линия — среднее за месяц, полоса — от минимума до максимума.",
  }[bucket];
  return `${what} ${wide ? "Тяните график мышью." : "Задержите палец и ведите — покажу замеры."}`;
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
  const shown = metric === "pressure" ? [...LINES.pressure, PULSE] : LINES[metric];
  return (
    <>
      {shown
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
