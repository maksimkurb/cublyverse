// Cooking timers outside cook mode (the timers live on the server) and the
// choice of the phone and the voice speakers that ring when one is due.

import { useEffect, useRef, useState } from "react";

import { describeApiError } from "../../api/errors";
import { Button, Notice, SelectField } from "../../ui/controls";
import { kubiReact } from "../../ui/kubi/motion";
import { formatCountdown, remainingSeconds, rungLabel } from "./cook";
import { CheckRow } from "./OptionRows";
import {
  useCancelFoodTimer,
  useFoodTimerPhone,
  useFoodTimers,
  useSetFoodTimerPhone,
  useSetFoodTimerSpeakers,
  useTestFoodTimerPhone,
} from "./data";

import "../../ui/rows.css";
import "./food.css";
import "./recipe.css";

interface ServerTimer {
  id: string;
  label: string;
  ends_at: string;
  rung: boolean;
}

/** The end of a server timer on this device's clock. */
export function localEndsAt(endsAt: string, serverTime: string, receivedAt: number): number {
  return Date.parse(endsAt) - Date.parse(serverTime) + receivedAt;
}

function TimerList({ workspaceId, timers, serverTime, receivedAt }: { workspaceId: string; timers: ServerTimer[]; serverTime: string; receivedAt: number }) {
  const cancel = useCancelFoodTimer();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const tick = window.setInterval(() => setNow(Date.now()), 500);
    return () => window.clearInterval(tick);
  }, []);

  // Rings only for a timer seen counting down here, not one already done.
  const running = useRef(new Set<string>());
  useEffect(() => {
    for (const timer of timers) {
      if (!timer.rung && remainingSeconds(localEndsAt(timer.ends_at, serverTime, receivedAt), now) > 0) {
        running.current.add(timer.id);
      } else if (running.current.delete(timer.id)) {
        kubiReact("alarm");
      }
    }
  }, [timers, serverTime, receivedAt, now]);

  return (
    <ul className="food-cook__active food-timers" aria-label="Запущенные таймеры">
      {timers.map((timer) => {
        const left = remainingSeconds(localEndsAt(timer.ends_at, serverTime, receivedAt), now);
        const done = timer.rung || left <= 0;
        return (
          <li key={timer.id} className={done ? "food-cook__fire" : undefined}>
            <span className="food-cook__tlabel">{timer.label}</span>
            <b className="food-cook__tleft">{done ? rungLabel(localEndsAt(timer.ends_at, serverTime, receivedAt), now) : formatCountdown(left)}</b>
            <button
              type="button"
              className="food-cook__tbtn"
              aria-label={done ? `Отключить таймер: ${timer.label}` : `Остановить таймер: ${timer.label}`}
              onClick={() => void cancel.mutateAsync({ params: { path: { id: workspaceId, timer_id: timer.id } } })}
            >
              {done ? "Отключить" : "Стоп"}
            </button>
          </li>
        );
      })}
    </ul>
  );
}

/** The running timers of the space; nothing when there are none. */
export function ActiveTimers({ workspaceId }: { workspaceId: string }) {
  const query = useFoodTimers(workspaceId);
  if (!query.data || query.data.timers.length === 0) {
    return null;
  }
  return <TimerList workspaceId={workspaceId} timers={query.data.timers} serverTime={query.data.server_time} receivedAt={query.dataUpdatedAt} />;
}

function guessPlatform(): "android" | "ios" {
  return /iphone|ipad|ipod/i.test(navigator.userAgent) ? "ios" : "android";
}

/** «Which phone is yours» and the speakers of the household, with a test. */
export function TimerAlarmSettings({ workspaceId }: { workspaceId: string }) {
  const settings = useFoodTimerPhone(workspaceId);
  const setPhone = useSetFoodTimerPhone();
  const setSpeakers = useSetFoodTimerSpeakers();
  const test = useTestFoodTimerPhone();
  const [platform, setPlatform] = useState<"android" | "ios" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [tested, setTested] = useState(false);
  const path = { params: { path: { id: workspaceId } } };

  if (settings.isPending || !settings.data || !settings.data.available) {
    return (
      <div className="food-inset">
        <div className="food-block">
          {settings.isPending ? (
            <p role="status">Спрашиваем Home Assistant…</p>
          ) : !settings.data ? (
            <Notice tone="error">Не удалось загрузить настройки сигналов.</Notice>
          ) : (
            <p>Home Assistant не подключён: о таймере придёт только сообщение в мессенджер.</p>
          )}
        </div>
      </div>
    );
  }
  const data = settings.data;
  const chosenPlatform = platform ?? (data.selected?.platform as "android" | "ios" | undefined) ?? guessPlatform();

  async function run(action: () => Promise<unknown>) {
    setError(null);
    setTested(false);
    try {
      await action();
    } catch (cause) {
      setError(describeApiError(cause));
    }
  }

  return (
    <div className="food-inset">
      <div className="food-block">
        <SelectField
          label="Мой телефон"
          value={data.selected?.service ?? ""}
          onChange={(event) => {
            const service = event.target.value;
            void run(() => setPhone.mutateAsync({ ...path, body: { service, platform: chosenPlatform } }));
          }}
        >
          <option value="">не звонить</option>
          {data.phones.map((phone) => (
            <option key={phone.service} value={phone.service}>
              {phone.name}
            </option>
          ))}
        </SelectField>
        <SelectField
          label="Тип телефона"
          value={chosenPlatform}
          onChange={(event) => {
            const next = event.target.value as "android" | "ios";
            setPlatform(next);
            const service = data.selected?.service;
            if (service) {
              void run(() => setPhone.mutateAsync({ ...path, body: { service, platform: next } }));
            }
          }}
        >
          <option value="android">Android</option>
          <option value="ios">iPhone</option>
        </SelectField>
      </div>
      {data.speakers.length > 0 && (
        <>
          <h3 className="kb-group">Объявлять на колонках (для всей семьи)</h3>
          <ul className="kb-rows" aria-label="Объявлять на колонках">
            {data.speakers.map((speaker) => (
              <CheckRow
                key={speaker.entity_id}
                label={speaker.name}
                checked={data.selected_speakers.includes(speaker.entity_id)}
                onChange={(next) => {
                  const ids = next
                    ? [...data.selected_speakers, speaker.entity_id]
                    : data.selected_speakers.filter((id) => id !== speaker.entity_id);
                  void run(() => setSpeakers.mutateAsync({ ...path, body: { entity_ids: ids } }));
                }}
              />
            ))}
          </ul>
        </>
      )}
      <div className="food-block">
        {error && <Notice tone="error">{error}</Notice>}
        {tested && <p role="status">Сигнал отправлен.</p>}
        <Button
          block
          loading={test.isPending}
          disabled={!data.selected && data.selected_speakers.length === 0}
          onClick={() =>
            void run(async () => {
              await test.mutateAsync(path);
              setTested(true);
            })
          }
        >
          Проверить сигнал
        </Button>
      </div>
    </div>
  );
}
