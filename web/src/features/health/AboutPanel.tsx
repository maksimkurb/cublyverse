import { useState, type FormEvent } from "react";

import type { HealthProfile } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { plural } from "../../ui/plural";
import { Button, Notice, Sheet, Skeleton, Switch, TextField } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { pushToast } from "../../ui/toasts";
import { personName } from "../workspaces/SpaceMembers";
import { useHealthMutations, useHealthNorms, useHealthProfile, useHealthViewers } from "./data";
import { localInput, parseNumber } from "./form";
import { number } from "./format";
import type { HealthPanelProps } from "./panel";
import { selectDiary } from "./selection";
import { ShareDialog } from "./ShareDialog";

/** «Обо мне»: what the norms depend on, who sees the diary, and the norms. */
export function AboutPanel({ diary, tabs, switcher }: HealthPanelProps) {
  const host = useHost();
  const [norms, setNorms] = useState(false);
  const { leave } = useHealthMutations();
  const goal = diary.goal ? `Цель: ниже ${diary.goal.systolic}/${diary.goal.diastolic}` : "Нормы ещё не выбраны";

  async function refuse() {
    const sure = await host.showConfirm(`Больше не видеть дневник «${diary.display_name || "Без имени"}»? Вернуть доступ сможет только владелец.`);
    if (!sure) {
      return;
    }
    try {
      await leave.mutateAsync({ params: { path: { owner_id: diary.owner_id } } });
      selectDiary(null);
    } catch (cause) {
      await host.showAlert(`Не удалось отказаться: ${describeApiError(cause)}`);
    }
  }

  return (
    <HeroHeader
      title="Здоровье"
      shortTitle={goal}
      above={tabs}
      pinned
      right={switcher}
      heroTitle={goal}
      heroText={diary.assessed ? "По ней оцениваются замеры давления" : diary.mine ? "Укажите дату рождения, и замеры получат оценку" : "Владелец не указал дату рождения"}
      visual={<Kubi app="health" mood={diary.assessed ? "glad" : "wait"} fill={diary.assessed ? 0.9 : 0.3} />}
    >
      {diary.mine ? (
        <Person />
      ) : (
        <section aria-label="Доступ">
          <h2 className="kb-group">Доступ</h2>
          <p className="health-note">Только просмотр. Дату рождения и рост видит только владелец.</p>
          <div className="kb-stack">
            <Button block loading={leave.isPending} onClick={() => void refuse()}>
              Отказаться от доступа
            </Button>
          </div>
        </section>
      )}
      <section aria-label="Доступ и нормы">
        <h2 className="kb-group">{diary.mine ? "Доступ и нормы" : "Нормы"}</h2>
        <ul className="kb-rows">
          {diary.mine && <Viewers />}
          <li className="kb-row">
            <button type="button" className="kb-row__main" onClick={() => setNorms(true)}>
              <span className="kb-row__title">О нормах</span>
              <span className="kb-row__sub">таблицы и источники</span>
            </button>
            <span className="kb-row__chevron" aria-hidden="true" />
          </li>
        </ul>
        <p className="health-note">Дневник сравнивает замеры с порогами ВОЗ. Он не ставит диагноз и не заменяет врача.</p>
      </section>
      {norms && <NormsSheet onClose={() => setNorms(false)} />}
    </HeroHeader>
  );
}

function Person() {
  const query = useHealthProfile();
  if (query.isPending) {
    return (
      <div className="kb-stack">
        <Skeleton rows={3} />
      </div>
    );
  }
  if (query.isError) {
    return (
      <div className="kb-stack">
        <Notice tone="error">
          <span>Не удалось загрузить данные: {describeApiError(query.error)}</span>
          <button type="button" className="kb-link" onClick={() => void query.refetch()}>
            Повторить
          </button>
        </Notice>
      </div>
    );
  }
  return <PersonForm profile={query.data} />;
}

function PersonForm({ profile }: { profile: HealthProfile }) {
  const host = useHost();
  const { saveProfile, create } = useHealthMutations();
  const [birthDate, setBirthDate] = useState(profile.birth_date ?? "");
  const [height, setHeight] = useState(profile.height_cm === undefined ? "" : number(profile.height_cm, Number.isInteger(profile.height_cm) ? 0 : 1));
  const stored = profile.weight_kg === undefined ? "" : number(profile.weight_kg, 1);
  const [weight, setWeight] = useState(stored);
  const [risk, setRisk] = useState(profile.high_risk);
  const [error, setError] = useState<string | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const height_cm = height.trim() ? parseNumber(height) : undefined;
    const weight_kg = weight.trim() ? parseNumber(weight) : undefined;
    if (height_cm === null || weight_kg === null) {
      setError("Рост и вес должны быть числами.");
      host.haptic("error");
      return;
    }
    setError(null);
    try {
      await saveProfile.mutateAsync({ body: { ...(birthDate ? { birth_date: birthDate } : {}), ...(height_cm === undefined ? {} : { height_cm }), high_risk: risk } });
      // The weight is a reading of its own, so it also gets a chart.
      if (weight_kg !== undefined && weight !== stored) {
        await create.mutateAsync({ body: { kind: "weight", weight_kg, client_id: crypto.randomUUID() } });
      }
      host.haptic("success");
      pushToast("Сохранено");
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    }
  }

  return (
    <section aria-label="Обо мне">
      <h2 className="kb-group">
        Обо мне {profile.age !== undefined && <span>{`${profile.age} ${plural(profile.age, "год", "года", "лет")}`}</span>}
      </h2>
      <form className="health-form" onSubmit={submit} noValidate>
        <TextField label="Дата рождения" type="date" max={localInput(new Date()).slice(0, 10)} value={birthDate} onChange={(event) => setBirthDate(event.target.value)} />
        <div className="health-dates">
          <TextField label="Рост, см" inputMode="decimal" maxLength={5} value={height} onChange={(event) => setHeight(event.target.value)} />
          <TextField label="Вес, кг" inputMode="decimal" maxLength={5} value={weight} onChange={(event) => setWeight(event.target.value)} />
        </div>
        {profile.bmi !== undefined && (
          <p className="health-hint">
            Индекс массы тела {number(profile.bmi, 1)}
            {profile.bmi_text && `: ${profile.bmi_text.toLowerCase()}`}
          </p>
        )}
        <div className="health-risk">
          <span>
            <strong>Врач говорил, что у меня</strong>
            <small>болезнь сердца или сосудов, диабет, хроническая болезнь почек или высокий сердечно-сосудистый риск. Тогда цель строже: ниже 130/80</small>
          </span>
          <Switch aria-label="Врач говорил о болезни сердца, диабете или болезни почек" checked={risk} onCheckedChange={setRisk} />
        </div>
        {error && <Notice tone="error">{error}</Notice>}
        <Button type="submit" variant="primary" big block loading={saveProfile.isPending || create.isPending}>
          Сохранить
        </Button>
      </form>
    </section>
  );
}

function Viewers() {
  const query = useHealthViewers();
  const [open, setOpen] = useState(false);
  const viewers = query.data ?? [];
  const who = query.isPending
    ? "Загрузка…"
    : query.isError
      ? `Не удалось загрузить: ${describeApiError(query.error)}. Нажмите, чтобы повторить`
      : viewers.length === 0
        ? "Только вы"
        : `Вы и ещё ${viewers.length}: ${viewers.map(personName).join(", ")}`;
  return (
    <li className="kb-row">
      <button
        type="button"
        className="kb-row__main"
        disabled={query.isPending}
        onClick={() => (query.isError ? void query.refetch() : setOpen(true))}
      >
        <span className="kb-row__title">Кто видит мой дневник</span>
        <span className="kb-row__sub kb-row__sub--wrap">{who}</span>
      </button>
      <span className="kb-row__chevron" aria-hidden="true" />
      {open && <ShareDialog viewers={viewers} onClose={() => setOpen(false)} />}
    </li>
  );
}

/** The tables the server assesses by, with their sources. */
function NormsSheet({ onClose }: { onClose: () => void }) {
  const query = useHealthNorms();
  return (
    <Sheet title="О нормах" onClose={onClose}>
      {query.isPending && <Skeleton rows={4} />}
      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить нормы: {describeApiError(query.error)}</span>
          <button type="button" className="kb-link" onClick={() => void query.refetch()}>
            Повторить
          </button>
        </Notice>
      )}
      {query.data?.map((norm) => (
        <section key={norm.title} className="health-norm">
          <h3>{norm.title}</h3>
          <dl>
            {norm.rows.map((row) => (
              <div key={row.range}>
                <dt>{row.range}</dt>
                <dd>{row.title}</dd>
              </div>
            ))}
          </dl>
          {norm.note && <p>{norm.note}</p>}
          {norm.source && (
            <p>
              Источник:{" "}
              {norm.source_url ? (
                <a href={norm.source_url} target="_blank" rel="noreferrer">
                  {norm.source}
                </a>
              ) : (
                norm.source
              )}
            </p>
          )}
        </section>
      ))}
    </Sheet>
  );
}
