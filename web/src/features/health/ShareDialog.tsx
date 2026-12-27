import { useState } from "react";

import type { WorkspaceCandidate } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextField } from "../../ui/controls";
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
    <Sheet title="Кто видит мой дневник" onClose={onClose}>
      <p className="health-hint">
        Человек увидит замеры, графики, оценки и вашу цель по давлению, сможет скачать их файлом, но ничего не сможет изменить. По цели 130/80 можно понять, что стоит отметка
        врача.
      </p>
      <TextField
        label="Найти человека"
        hint="Здесь те, кто уже входил в Cublyverse. Новым людям бот пришлёт кнопку на дневник."
        placeholder="Имя или e-mail"
        value={search}
        onChange={(event) => setSearch(event.target.value)}
      />
      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить людей: {describeApiError(query.error)}</span>
          <Button size="s" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {query.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {query.isSuccess && people.length === 0 && (
        <p className="page__state">{search.trim() ? "Никого не найдено." : "Кроме вас, здесь пока никого нет."}</p>
      )}
      <ul className="health-people" aria-label="Люди">
        {people.map((person) => {
          const name = personName(person);
          return (
            <li key={person.user_id}>
              {/* The whole row is the target; the checkbox names it. */}
              <div className="health-person" onClick={() => toggle(person.user_id)}>
                <img className="avatar" src={person.avatar_url} alt="" loading="lazy" />
                <span className="health-person__text">
                  <span>{name}</span>
                  {person.email && person.email !== name && <small>{person.email}</small>}
                </span>
                <span onClick={(event) => event.stopPropagation()}>
                  <Checkbox checked={chosen.has(person.user_id)} onCheckedChange={() => toggle(person.user_id)} aria-label={name} />
                </span>
              </div>
            </li>
          );
        })}
      </ul>
      <div className="health-foot">
        <Button variant="primary" block loading={share.isPending} onClick={() => void save()}>
          {chosen.size > 0 ? `Открыть доступ · ${chosen.size}` : "Оставить только себе"}
        </Button>
      </div>
    </Sheet>
  );
}
