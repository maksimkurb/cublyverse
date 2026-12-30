import { useState } from "react";

import type { HealthKind, HealthReading } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { Notice, Segmented, Skeleton } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { openSectionTab } from "../../ui/SectionTabs";
import { DAY } from "./chart";
import { useHealthReadings } from "./data";
import { ExportButton } from "./ExportDialog";
import { readingValue, startOfDay } from "./format";
import { healthHero } from "./hero";
import type { HealthPanelProps } from "./panel";
import { NewReading } from "./ReadingForm";
import { ReadingList } from "./ReadingList";
import { HEALTH_TABS } from "./tabs";

const KINDS: ReadonlyArray<{ value: HealthKind; label: string }> = [
  { value: "pressure", label: "Давление" },
  { value: "glucose", label: "Сахар" },
  { value: "weight", label: "Вес" },
];
const KIND_KEY = "health.kind";

/** What was entered last is opened first. */
function storedKind(): HealthKind {
  try {
    const stored = localStorage.getItem(KIND_KEY);
    return KINDS.find((kind) => kind.value === stored)?.value ?? "pressure";
  } catch {
    return "pressure";
  }
}

/** «Сегодня»: the state in the header, the entry, and the readings of the day. */
export function TodayPanel({ diary, tabs, switcher }: HealthPanelProps) {
  const [kind, setKind] = useState(storedKind);
  const [saved, setSaved] = useState<HealthReading | null>(null);
  const today = useHealthReadings(diary.owner_id, { from: startOfDay(new Date()).toISOString() });
  const readings = today.data?.pages.flatMap((page) => page.items) ?? [];
  const hero = healthHero(diary);

  function choose(next: HealthKind) {
    setKind(next);
    setSaved(null);
    try {
      localStorage.setItem(KIND_KEY, next);
    } catch {
      // Private mode: the choice just is not remembered.
    }
  }

  return (
    <HeroHeader
      title="Здоровье"
      shortTitle={hero.title}
      above={tabs}
      pinned
      right={switcher}
      heroTitle={hero.title}
      heroText={hero.text}
      visual={<Kubi app="health" mood={hero.mood} fill={hero.fill} />}
    >
      {diary.mine ? (
        <section aria-label="Новый замер">
          <Segmented label="Что измеряли" value={kind} options={KINDS} onChange={choose} />
          {/* Above the fields: on a phone the toast covers what is under the button. */}
          <div role="status">{saved && <Answer reading={saved} assessed={diary.assessed} />}</div>
          <NewReading
            key={kind}
            kind={kind}
            onSaved={(reading) => {
              setSaved(reading);
              if (reading) {
                kubiReact(["high", "urgent"].includes(reading.assessment.level) ? "shake" : "hop");
              }
            }}
          />
        </section>
      ) : (
        <p className="health-readonly">Только просмотр</p>
      )}
      {diary.latest && <ExportButton diary={diary} from={new Date(Date.now() - 29 * DAY)} to={new Date()} />}
      <section aria-label="Замеры за сегодня">
        <h2 className="kb-group">Замеры за сегодня</h2>
        {today.isPending && <Skeleton rows={2} />}
        {today.isError && (
          <div className="kb-stack">
            <Notice tone="error">
              <span>Не удалось загрузить замеры: {describeApiError(today.error)}</span>
              <button type="button" className="kb-link" onClick={() => void today.refetch()}>
                Повторить
              </button>
            </Notice>
          </div>
        )}
        {today.isSuccess && readings.length === 0 && <p className="health-note">Сегодня замеров ещё не было.</p>}
        <ReadingList readings={readings} editable={diary.mine} />
      </section>
    </HeroHeader>
  );
}

/** What the saved reading means and what to do about it. */
function Answer({ reading, assessed }: { reading: HealthReading; assessed: boolean }) {
  const { level, title, text, source } = reading.assessment;
  return (
    <div className={`health-answer health-answer--${level}`}>
      <strong>{title ? `${readingValue(reading)}: ${title.toLowerCase()}` : `${readingValue(reading)}: записано`}</strong>
      {text && <p>{text}</p>}
      {reading.pulse_note && <p>{reading.pulse_note}</p>}
      {source && <small>Источник: {source}</small>}
      {!assessed && reading.kind !== "weight" && (
        <button type="button" className="kb-link" onClick={() => openSectionTab(HEALTH_TABS, "about")}>
          Заполнить «Обо мне»
        </button>
      )}
    </div>
  );
}
