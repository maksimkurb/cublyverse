import { useState } from "react";

import type { HealthDiary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { Button, Notice, Sheet, Skeleton } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
import { IconCheck, IconEye } from "../../ui/icons";
import { Kubi } from "../../ui/kubi/Kubi";
import { openSectionTab, SectionTabs, useSectionTab } from "../../ui/SectionTabs";
import { AboutPanel } from "./AboutPanel";
import { HistoryPanel } from "./HistoryPanel";
import { selectDiary, useCurrentDiary } from "./selection";
import { HEALTH_TABS } from "./tabs";
import { TodayPanel } from "./TodayPanel";

import "../../ui/rows.css";
import "./health.css";

/** The health diary: a quick entry, the history with charts, and the person. */
export default function HealthScreen() {
  usePageTitle("Здоровье");
  const tab = useSectionTab(HEALTH_TABS);
  const { query, diaries, current } = useCurrentDiary();
  const open = (next: typeof tab) => {
    openSectionTab(HEALTH_TABS, next);
    // The tabs are at hand in the middle of a page; the next one starts at its top.
    window.scrollTo({ top: 0 });
  };
  const tabs = <SectionTabs tabs={HEALTH_TABS} value={tab} onChange={open} />;

  if (!current) {
    return (
      <div className="page page--health">
        <HeroHeader title="Здоровье" above={tabs} pinned heroTitle="Дневник" visual={<Kubi app="health" mood="calm" fill={0.5} />}>
          <div className="kb-stack">
            {query.isError ? (
              <Notice tone="error">
                <span>Не удалось загрузить дневник: {describeApiError(query.error)}</span>
                <button type="button" className="kb-link" onClick={() => void query.refetch()}>
                  Повторить
                </button>
              </Notice>
            ) : (
              <Skeleton rows={4} />
            )}
          </div>
        </HeroHeader>
      </div>
    );
  }

  const Panel = tab === "history" ? HistoryPanel : tab === "about" ? AboutPanel : TodayPanel;
  return (
    <div className="page page--health">
      {/* The key drops the period and the drafts of the other diary. */}
      <Panel
        key={current.owner_id}
        diary={current}
        tabs={tabs}
        switcher={diaries.length > 1 ? <DiaryButton diaries={diaries} current={current} /> : null}
      />
    </div>
  );
}

const diaryName = (diary: HealthDiary) => (diary.mine ? "Мой дневник" : diary.display_name || "Без имени");

/** Switches between the own diary and those opened to the user. */
function DiaryButton({ diaries, current }: { diaries: HealthDiary[]; current: HealthDiary }) {
  const host = useHost();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button className="space-button" aria-label={`${diaryName(current)}. Переключить дневник`} onClick={() => setOpen(true)}>
        <IconEye />
        <span className="space-button__name">{current.mine ? "Мой" : diaryName(current)}</span>
        <span aria-hidden="true">▾</span>
      </Button>
      {open && (
        <Sheet title="Чей дневник" onClose={() => setOpen(false)}>
          <ul className="kb-rows" aria-label="Дневники">
            {diaries.map((diary) => (
              <li className="kb-row" key={diary.owner_id}>
                <span className="kb-row__lead">
                  <img src={diary.avatar_url} alt="" loading="lazy" />
                </span>
                <button
                  type="button"
                  className="kb-row__main"
                  aria-pressed={diary.owner_id === current.owner_id}
                  onClick={() => {
                    host.haptic("selection");
                    selectDiary(diary.owner_id);
                    setOpen(false);
                  }}
                >
                  <span className="kb-row__title">{diaryName(diary)}</span>
                  {!diary.mine && <span className="kb-row__sub">Только просмотр</span>}
                </button>
                {diary.owner_id === current.owner_id && (
                  <span className="kb-row__value">
                    <IconCheck />
                  </span>
                )}
              </li>
            ))}
          </ul>
        </Sheet>
      )}
    </>
  );
}
