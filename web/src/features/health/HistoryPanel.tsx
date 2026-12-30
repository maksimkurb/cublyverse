import { memo, useCallback, useMemo, useState } from "react";

import type { HealthKind, HealthMetric, HealthSeries, HealthSummary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { Button, EmptyState, Notice, Segmented, Skeleton } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { openSectionTab } from "../../ui/SectionTabs";
import { DAY, limitsOf, monthRows, monthView, rangeLabel, type View } from "./chart";
import { useHealthReadings, useHealthSeries, useHealthSummary } from "./data";
import { ExportButton } from "./ExportDialog";
import { digitsOf, groupByDay, LINES, lineLabel, METRICS, number, readingsCount, startOfDay } from "./format";
import { HealthChart } from "./HealthChart";
import type { HealthPanelProps } from "./panel";
import { ReadingList } from "./ReadingList";
import { HEALTH_TABS } from "./tabs";

const WHOLE = [{}];

/** «История»: the chart, and below it everything about the period on the chart. */
export function HistoryPanel({ diary, tabs, switcher }: HealthPanelProps) {
  const [metric, setMetric] = useState<HealthMetric>("pressure");
  const today = startOfDay(new Date()).getTime();
  const [request, setRequest] = useState<View>(() => ({ start: today - 29 * DAY, end: today + DAY }));
  const [period, setPeriod] = useState<View>(request);
  // One small request gives the borders, the axis, the months and the overview.
  const [history] = useHealthSeries(diary.owner_id, metric, "month", WHOLE);
  const firstAt = history.data?.first_at;
  const limits = useMemo(() => limitsOf(firstAt, new Date(today)), [firstAt, today]);

  // The list and the averages speak of whole days.
  const from = startOfDay(new Date(period.start + DAY / 2)).getTime();
  const to = Math.max(from + DAY, startOfDay(new Date(period.end + DAY / 2)).getTime());
  const bounds = { from: new Date(from).toISOString(), to: new Date(to).toISOString() };
  const summary = useHealthSummary(diary.owner_id, metric, bounds.from, bounds.to);

  const settle = useCallback((view: View) => {
    setPeriod((current) => (current.start === view.start && current.end === view.end ? current : view));
  }, []);
  const openMonth = useCallback((at: string) => {
    setRequest(monthView(at));
    document.querySelector(".health-metrics")?.scrollIntoView({ block: "start" });
  }, []);

  const none = history.isSuccess && history.data.points.length === 0;
  return (
    <HeroHeader
      title="Здоровье"
      shortTitle={headline(metric, summary.data)}
      above={tabs}
      pinned
      right={switcher}
      heroTitle={none ? "Истории пока нет" : headline(metric, summary.data)}
      heroText={none ? undefined : rangeLabel({ start: from, end: to })}
      visual={<Kubi app="health" mood="calm" fill={none ? 0.25 : 0.7} />}
    >
      {!none && <ExportButton diary={diary} from={new Date(from)} to={new Date(to - 1)} />}
      <div className="health-metrics">
        <Segmented
          label="Показатель"
          value={metric}
          options={METRICS}
          onChange={(next) => {
            setRequest(period);
            setMetric(next);
          }}
        />
      </div>
      {!diary.mine && <p className="health-readonly">Только просмотр</p>}
      <div className="kb-stack">
        {history.isPending && <Skeleton rows={4} card />}
        {history.isError && (
          <Notice tone="error">
            <span>Не удалось загрузить историю: {describeApiError(history.error)}</span>
            <button type="button" className="kb-link" onClick={() => void history.refetch()}>
              Повторить
            </button>
          </Notice>
        )}
      </div>
      {none && (
        <EmptyState title="Замеров пока нет">
          {diary.mine ? "Запишите первый замер, и здесь появится график." : "Когда появятся замеры, здесь будет график."}
        </EmptyState>
      )}
      {none && diary.mine && (
        <div className="kb-stack">
          <Button variant="primary" big block onClick={() => openSectionTab(HEALTH_TABS, "today")}>
            Записать замер
          </Button>
        </div>
      )}
      {history.data && !none && (
        <>
          {/* The key starts the axis and the lines of another metric afresh. */}
          <HealthChart key={metric} ownerId={diary.owner_id} metric={metric} history={history.data} limits={limits} request={request} onSettle={settle} />
          {summary.data && <Summary metric={metric} summary={summary.data} />}
          {summary.isError && <p className="health-note">Не удалось посчитать средние: {describeApiError(summary.error)}</p>}
          <Months key={`${metric}-months`} metric={metric} history={history.data} onOpen={openMonth} />
          <Readings ownerId={diary.owner_id} metric={metric} from={bounds.from} to={bounds.to} editable={diary.mine} />
        </>
      )}
    </HeroHeader>
  );
}

/** The average of the period: the one main number. */
function headline(metric: HealthMetric, summary: HealthSummary | undefined): string {
  if (!summary) {
    return "История";
  }
  const average = (line: string) => summary.lines.find((item) => item.line === line)?.average;
  const digits = digitsOf(metric);
  if (metric === "pressure") {
    const [upper, lower] = [average("systolic"), average("diastolic")];
    return upper === undefined || lower === undefined ? "Без замеров" : `В среднем ${number(upper)}/${number(lower)}`;
  }
  const line = summary.lines.find((item) => item.line !== "other") ?? summary.lines[0];
  if (!line) {
    return "Без замеров";
  }
  const name = { fasting: "Натощак", after_meal: "После еды", other: "Сахар", pulse: "Пульс", weight: "Вес" }[line.line] ?? "";
  return `${name} в среднем ${number(line.average, digits)}`;
}

/** The average pulse beside the averages of the pressure. */
const pulseOf = (metric: HealthMetric, pulse: number | undefined) => (metric === "pressure" && pulse !== undefined ? `, пульс ${number(pulse)}` : "");

/** The colours of the distribution, like the scale of a blood pressure monitor. */
const ZONES: Record<HealthSummary["histogram"][number]["zone"], string> = { uncoloured: "", green: "ниже порога", yellow: "повышенное", red: "высокое" };

const Summary = memo(function Summary({ metric, summary }: { metric: HealthMetric; summary: HealthSummary }) {
  const digits = digitsOf(metric);
  const [reading, setReading] = useState(false);
  if (summary.count === 0) {
    return null;
  }
  const most = Math.max(...summary.histogram.map((bar) => bar.count), 1);
  return (
    <>
      <section aria-label="За период на графике">
        <h2 className="kb-group">
          За период на графике <span>{readingsCount(summary.count)}</span>
        </h2>
        <ul className="kb-rows health-facts">
          {summary.lines.map((line) => (
            <li className="kb-row" key={line.line}>
              <span className="kb-row__main">
                <span className="kb-row__title">{lineLabel(metric, line.line)}, среднее</span>
                <span className="kb-row__sub">
                  от {number(line.min, digits)} до {number(line.max, digits)}, медиана {number(line.median, digits)}
                  {line.trimmed !== undefined && `, без крайних 10% ${number(line.trimmed, digits)}`}
                </span>
              </span>
              <span className="kb-row__value">{number(line.average, digits)}</span>
            </li>
          ))}
          {summary.counters.map((counter) => (
            <li className="kb-row" key={counter.label}>
              <span className="kb-row__main">
                <span className="kb-row__title">{counter.label}</span>
              </span>
              <span className="kb-row__value">{counter.count}</span>
            </li>
          ))}
        </ul>
      </section>

      {summary.day_parts.length > 0 && (
        <section aria-label="По времени суток">
          <h2 className="kb-group">По времени суток, среднее</h2>
          <ul className="kb-rows health-facts">
            {summary.day_parts.map((part) => (
              <li className="kb-row" key={part.label}>
                <span className="kb-row__main">
                  <span className="kb-row__title">{part.label}</span>
                  <span className="kb-row__sub">
                    {readingsCount(part.count)}
                    {pulseOf(metric, part.averages.pulse)}
                  </span>
                </span>
                <span className="kb-row__value">
                  {LINES[metric]
                    .filter((line) => part.averages[line.key] !== undefined)
                    .map((line) => number(part.averages[line.key], digits))
                    .join("/")}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {summary.histogram.length > 0 && (
        <section aria-label="Распределение верхнего давления">
          <h2 className="kb-group">Распределение верхнего давления</h2>
          <dl className="health-bars">
            {summary.histogram.map((bar) => (
              <div key={bar.label} className={`health-bars__row health-bars__row--${bar.zone}`}>
                <dt>{bar.label}</dt>
                <dd>
                  <i style={{ width: `${(bar.count / most) * 100}%` }} aria-hidden="true" />
                  <span>{bar.count}</span>
                  {ZONES[bar.zone] && <span className="cv-sr-only">{ZONES[bar.zone]}</span>}
                </dd>
              </div>
            ))}
          </dl>
          {summary.histogram.some((bar) => bar.zone !== "uncoloured") && (
            <ul className="health-zones" aria-label="Цвета полос">
              {(["green", "yellow", "red"] as const).map((zone) => (
                <li key={zone} className={`health-bars__row--${zone}`}>
                  {ZONES[zone]}
                </li>
              ))}
            </ul>
          )}
          <div className="health-note">
            <button type="button" className="kb-link" aria-expanded={reading} onClick={() => setReading(!reading)}>
              Как читать распределение
            </button>
            {reading && (
              <p>
                Полоса показывает, сколько раз верхнее давление попало в эти границы. Если длинные полосы стоят рядом, давление ровное. Если они
                разбросаны, оно скачет. Цвета как на тонометре: зелёный — ниже порога, жёлтый — повышенное, красный — высокое. Чем больше жёлтых и
                красных полос, тем важнее показать записи врачу.
              </p>
            )}
          </div>
        </section>
      )}
    </>
  );
});

const MONTHS_AT_ONCE = 12;

/** Averages by month with the change since the previous one: the long trend. */
const Months = memo(function Months({ metric, history, onOpen }: { metric: HealthMetric; history: HealthSeries; onOpen: (at: string) => void }) {
  const [shown, setShown] = useState(MONTHS_AT_ONCE);
  const rows = useMemo(() => monthRows(metric, history.points, new Date()), [metric, history.points]);
  const digits = digitsOf(metric);
  const join = metric === "glucose" ? " · " : "/";
  const name = (at: string) => {
    const text = new Date(at).toLocaleDateString("ru-RU", { month: "long", year: "numeric" }).replace(" г.", "");
    return text.charAt(0).toUpperCase() + text.slice(1);
  };
  const change = (value: number | undefined) => (value === undefined ? "—" : value === 0 ? "0" : `${value > 0 ? "+" : "−"}${number(Math.abs(value), digits)}`);
  if (rows.length === 0) {
    return null;
  }
  return (
    <section aria-label="По месяцам">
      <h2 className="kb-group">По месяцам, среднее</h2>
      {metric === "glucose" && <p className="health-note">Первое число — натощак, второе — через 2 часа после еды.</p>}
      <ul className="kb-rows health-facts">
        {rows.slice(0, shown).map((row) => (
          <li className="kb-row" key={row.at}>
            <button type="button" className="kb-row__main" onClick={() => onOpen(row.at)}>
              <span className="kb-row__title">
                {name(row.at)}
                {row.current && ", идёт"}
              </span>
              <span className="kb-row__sub">
                {readingsCount(row.count)}
                {(metric === "pressure" || metric === "glucose") && history.assessed && `, выше нормы ${row.above}`}
                {pulseOf(metric, row.pulse)}
              </span>
            </button>
            <span className="kb-row__value kb-row__value--stack health-month">
              {row.averages.map((value) => (value === undefined ? "—" : number(value, digits))).join(join)}
              <small>
                {row.few
                  ? "мало замеров"
                  : row.previous === undefined
                    ? "первый месяц"
                    : row.changes.every((value) => value === undefined)
                      ? "не с чем сравнить"
                      : `${row.changes.map(change).join(join)}${row.adjacent ? "" : ` к ${new Date(row.previous).toLocaleDateString("ru-RU", { day: "numeric", month: "long" }).replace(/^\d+ /, "")}`}`}
              </small>
            </span>
          </li>
        ))}
      </ul>
      {rows.length > shown && (
        <div className="health-note">
          <button type="button" className="kb-link" onClick={() => setShown(shown + MONTHS_AT_ONCE)}>
            Показать ещё
          </button>
        </div>
      )}
    </section>
  );
});

/** The readings of the period by days; the pulse is stored with the pressure. */
const Readings = memo(function Readings({
  ownerId,
  metric,
  from,
  to,
  editable,
}: {
  ownerId: string;
  metric: HealthMetric;
  from: string;
  to: string;
  editable: boolean;
}) {
  const kind: HealthKind = metric === "pulse" ? "pressure" : metric;
  const query = useHealthReadings(ownerId, { kind, from, to });
  const days = groupByDay(query.data?.pages.flatMap((page) => page.items) ?? []);
  return (
    <section aria-label="Замеры за период">
      {query.isPending && <Skeleton rows={4} />}
      {query.isError && (
        <div className="kb-stack">
          <Notice tone="error">
            <span>Не удалось загрузить замеры: {describeApiError(query.error)}</span>
            <button type="button" className="kb-link" onClick={() => void query.refetch()}>
              Повторить
            </button>
          </Notice>
        </div>
      )}
      {days.map((day) => (
        <div key={day.key}>
          <h2 className="kb-group">{day.label}</h2>
          <ReadingList readings={day.items} editable={editable} />
        </div>
      ))}
      {query.hasNextPage && (
        <div className="health-note">
          <button type="button" className="kb-link" disabled={query.isFetchingNextPage} aria-busy={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            Показать ещё
          </button>
        </div>
      )}
    </section>
  );
});
