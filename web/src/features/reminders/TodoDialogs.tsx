import { useState, type FormEvent } from "react";

import type { TodoList } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextAreaField, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { personName } from "../workspaces/SpaceMembers";
import { useShareTodoList, useTodoPeople } from "./todoData";

/** One text to enter: the name of a list or the text of an item. */
export function TodoTextDialog({
  title,
  label,
  placeholder,
  initial = "",
  maxLength,
  multiline = false,
  submitLabel,
  onSubmit,
  onClose,
}: {
  title: string;
  label: string;
  placeholder?: string;
  initial?: string;
  maxLength: number;
  multiline?: boolean;
  submitLabel: string;
  /** Saves the text; a rejection is shown in the dialog. */
  onSubmit: (value: string) => Promise<void>;
  onClose: () => void;
}) {
  useHostBackButton(onClose);
  const host = useHost();
  const [value, setValue] = useState(initial);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!value.trim()) {
      setError("Поле не может быть пустым.");
      host.haptic("error");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSubmit(value.trim());
      host.haptic("success");
      onClose();
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
      setBusy(false);
    }
  }

  const Field = multiline ? TextAreaField : TextField;
  return (
    <Sheet title={title} onClose={onClose}>
      <form className="cv-form" onSubmit={submit} noValidate>
        {error && <Notice tone="error">{error}</Notice>}
        <Field
          label={label}
          placeholder={placeholder}
          maxLength={maxLength}
          value={value}
          onChange={(event: { target: { value: string } }) => setValue(event.target.value)}
        />
        <Button type="submit" variant="primary" block loading={busy}>
          {submitLabel}
        </Button>
      </form>
    </Sheet>
  );
}

/** Picks the people of a list by name; the bot tells the new ones about it. */
export function TodoShareDialog({ list, currentUserId, onClose }: { list: TodoList; currentUserId: string; onClose: () => void }) {
  useHostBackButton(onClose);
  const host = useHost();
  const share = useShareTodoList();
  const [search, setSearch] = useState("");
  const query = useTodoPeople(search);
  const others = list.members.filter((member) => member.user_id !== currentUserId);
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(others.map((member) => member.user_id)));

  // People with access stay visible even when the capped answer misses them.
  const found = query.data ?? [];
  const people = [
    ...(search.trim() ? [] : others.filter((member) => !found.some((person) => person.user_id === member.user_id))).map(
      (member) => ({ ...member, email: "" }),
    ),
    ...found,
  ];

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
      const result = await share.mutateAsync({ params: { path: { id: list.id } }, body: { user_ids: [...chosen] } });
      host.haptic("success");
      onClose();
      if (result.unreached.length > 0) {
        await host.showAlert(
          `Доступ открыт, но бот не смог написать: ${result.unreached.join(", ")}. Список уже виден в приложении.`,
        );
      } else {
        pushToast(result.notified > 0 ? "Доступ открыт, бот отправил сообщение" : "Доступ сохранён");
      }
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось поделиться: ${describeApiError(cause)}`);
    }
  }

  return (
    <Sheet title={`Кому открыть «${list.title}»`} className="todo-share" onClose={onClose}>
      <TextField
        label="Найти человека"
        hint="Здесь те, кто уже входил в Cublyverse. Новым людям бот пришлёт кнопку на список."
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
      <ul className="todo-people" aria-label="Люди">
        {people.map((person) => {
          const name = personName(person);
          return (
            <li key={person.user_id}>
              {/* The whole row is the target; the checkbox names it. */}
              <div className="person" onClick={() => toggle(person.user_id)}>
                <img className="avatar" src={person.avatar_url} alt="" loading="lazy" />
                <div className="person__text">
                  <span className="person__name">{name}</span>
                  {person.email && person.email !== name && <span className="person__meta">{person.email}</span>}
                </div>
                <span onClick={(event) => event.stopPropagation()}>
                  <Checkbox checked={chosen.has(person.user_id)} onCheckedChange={() => toggle(person.user_id)} aria-label={name} />
                </span>
              </div>
            </li>
          );
        })}
      </ul>
      <div className="todo-share__foot">
        <Button variant="primary" block loading={share.isPending} onClick={() => void save()}>
          {chosen.size > 0 ? `Открыть доступ · ${chosen.size}` : "Оставить только себе"}
        </Button>
      </div>
    </Sheet>
  );
}
