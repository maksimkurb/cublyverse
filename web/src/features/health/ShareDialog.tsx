import { useState } from "react";

import type { WorkspaceCandidate } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, SearchField, Sheet, Skeleton } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { personName } from "../workspaces/SpaceMembers";
import { useHealthMutations, useHealthPeople } from "./data";

/** Picks who can read the own diary. */
export function ShareDialog({ viewers, onClose }: { viewers: WorkspaceCandidate[]; onClose: () => void }) {
  const host = useHost();
  const { share } = useHealthMutations();
  const [search, setSearch] = useState("");
  const query = useHealthPeople(search);
  const [chosen, setChosen] = useState(() => new Set(viewers.map((viewer) => viewer.user_id)));

  // Readers stay visible even when the capped answer misses them.
  const found = query.data ?? [];
  const people = [...(search.trim() ? [] : viewers.filter((viewer) => !found.some((person) => person.user_id === viewer.user_id))), ...found];

  function toggle(id: string) {
    host.haptic("selection");
    setChosen((current) => {
      const next = new Set(current);
      if (!next.delete(id)) {
        next.add(id);
      }
      return next;
    });
  }

  async function save() {
    try {
      await share.mutateAsync({ body: { user_ids: [...chosen] } });
      host.haptic("success");
      pushToast(chosen.size > 0 ? "Доступ сохранён" : "Дневник видите только вы");
      onClose();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось сохранить доступ: ${describeApiError(cause)}`);
    }
  }

  return (
    <Sheet
      title="Кто видит мой дневник"
      onClose={onClose}
      footer={
        <Button variant="primary" big block loading={share.isPending} onClick={() => void save()}>
          {chosen.size > 0 ? `Открыть доступ · ${chosen.size}` : "Оставить только себе"}
        </Button>
      }
    >
      <div className="cv-form">
        <p className="health-hint">
          Человек увидит замеры, графики, оценки и вашу цель по давлению, сможет скачать их файлом, но ничего не сможет изменить. По цели 130/80 можно понять, что стоит отметка
          врача.
        </p>
        <SearchField label="Найти человека" placeholder="Имя или e-mail" value={search} onChange={setSearch} />
        <p className="health-hint">Здесь те, кто уже входил в Cublyverse. Новым людям бот пришлёт кнопку на дневник.</p>
        {query.isError && (
          <Notice tone="error">
            <span>Не удалось загрузить людей: {describeApiError(query.error)}</span>
            <button type="button" className="kb-link" onClick={() => void query.refetch()}>
              Повторить
            </button>
          </Notice>
        )}
        {query.isPending && <Skeleton rows={3} />}
        {query.isSuccess && people.length === 0 && (
          <p className="health-hint">{search.trim() ? "Никого не найдено." : "Кроме вас, здесь пока никого нет."}</p>
        )}
        <ul className="kb-rows" aria-label="Люди">
          {people.map((person) => {
            const name = personName(person);
            return (
              <li className="kb-row" key={person.user_id}>
                <span className="kb-row__lead">
                  <img src={person.avatar_url} alt="" loading="lazy" />
                </span>
                <button type="button" className="kb-row__main" onClick={() => toggle(person.user_id)}>
                  <span className="kb-row__title">{name}</span>
                  {person.email && person.email !== name && <span className="kb-row__sub">{person.email}</span>}
                </button>
                <Checkbox checked={chosen.has(person.user_id)} onCheckedChange={() => toggle(person.user_id)} aria-label={name} />
              </li>
            );
          })}
        </ul>
      </div>
    </Sheet>
  );
}
