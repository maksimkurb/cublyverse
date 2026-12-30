import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import type { TodoItem, TodoList } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { setQueryParam, useQueryParam } from "../../router/router";
import { AddButton, Checkbox, EmptyState, Menu, Notice, Skeleton, type MenuItem } from "../../ui/controls";
import { AskField } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconBack, IconUsers } from "../../ui/icons";
import { FillRing, Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { pushToast } from "../../ui/toasts";
import { useAfterAssistant } from "./afterAssistant";
import { TodoShareDialog, TodoTextDialog } from "./TodoDialogs";
import {
  useAddTodoItem,
  useClearDoneTodoItems,
  useCreateTodoList,
  useDeleteTodoItem,
  useDeleteTodoList,
  useLeaveTodoList,
  useRenameTodoList,
  useTodoLists,
  useUpdateTodoItem,
} from "./todoData";
import { todoListHero, todoListLine, todoOverviewHero, todoPeopleLine } from "./todoHero";

const TITLE_MAX = 80;
const TEXT_MAX = 500;
/** A toast names the deleted item, not all of a long one. */
const TOAST_TEXT_MAX = 40;

function openList(id: string) {
  setQueryParam("list", id);
}

/** Closes the open list; does nothing without one. */
export function closeList() {
  setQueryParam("list", null, true);
}

/** «Списки»: every to-do list, or the one named in the address. */
export function TodoPanel({ tabs, currentUserId }: { tabs: ReactNode; currentUserId: string }) {
  const listId = useQueryParam("list");
  const [openShared, setOpenShared] = useState(false);
  const query = useTodoLists(openShared);
  const refetch = query.refetch;
  useAfterAssistant(() => void refetch());
  const lists = query.data ?? [];
  const current = listId ? lists.find((list) => list.id === listId) : undefined;
  const shared = (current?.members.length ?? 0) > 1;
  if (shared !== openShared) {
    setOpenShared(shared);
  }

  const problem = query.isError ? (
    <Notice tone="error">
      <span>Не удалось загрузить списки: {describeApiError(query.error)}</span>
      <button type="button" className="kb-link" onClick={() => void query.refetch()}>
        Повторить
      </button>
    </Notice>
  ) : query.isPending ? (
    <Skeleton />
  ) : null;

  if (current) {
    return <OpenList key={current.id} tabs={tabs} list={current} currentUserId={currentUserId} />;
  }
  return (
    <Overview tabs={tabs} lists={lists} loaded={query.isSuccess} currentUserId={currentUserId}>
      {problem}
      {listId && query.isSuccess && (
        <Notice>
          <span>Этого списка больше нет, или вам закрыли доступ.</span>
        </Notice>
      )}
    </Overview>
  );
}

function Overview({
  tabs,
  lists,
  loaded,
  currentUserId,
  children,
}: {
  tabs: ReactNode;
  lists: TodoList[];
  loaded: boolean;
  currentUserId: string;
  children: ReactNode;
}) {
  const create = useCreateTodoList();
  const host = useHost();
  const [title, setTitle] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const hero = todoOverviewHero(lists);

  async function submit() {
    try {
      const list = await create.mutateAsync({ body: { title: title.trim() } });
      host.haptic("success");
      openList(list.id);
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось создать список: ${describeApiError(cause)}`);
    }
  }

  return (
    <>
      <HeroHeader
        above={tabs}
        title="Списки дел"
        shortTitle={loaded ? hero.title : "Списки дел"}
        heroTitle={loaded ? hero.title : undefined}
        heroText={loaded ? hero.text : undefined}
        visual={<Kubi app="reminders" mood={hero.mood} fill={hero.fill} />}
        actions={
          loaded && lists.length === 0 ? (
            <HeroButton onClick={() => inputRef.current?.focus()}>Новый список</HeroButton>
          ) : undefined
        }
      >
        <div className="kb-stack">
          {children}
          {loaded && lists.length === 0 && (
            <EmptyState title="Назовите первый список">
              Впишите название в поле внизу. Например: дача, сборы в отпуск или подарки
            </EmptyState>
          )}
          {lists.length > 0 && (
            <AddButton onClick={() => inputRef.current?.focus()}>
              Новый список
            </AddButton>
          )}
        </div>
        {lists.length > 0 && (
          <ul className="kb-rows todo-lists" aria-label="Списки дел">
            {lists.map((list) => (
              <li className="kb-row" key={list.id}>
                <span className="kb-row__lead" aria-hidden="true">
                  <FillRing fill={list.items.length > 0 ? todoListHero(list).fill : 0} />
                </span>
                <button type="button" className="kb-row__main kb-row__main--stretch" onClick={() => openList(list.id)}>
                  <span className="kb-row__title">{list.title}</span>
                  <span className="kb-row__sub">{todoListLine(list, currentUserId)}</span>
                </button>
                {list.members.length > 1 && (
                  <span className="todo-lists__shared">
                    <IconUsers size={20} aria-hidden="true" />
                    <span className="cv-sr-only">Общий список</span>
                  </span>
                )}
              </li>
            ))}
          </ul>
        )}
      </HeroHeader>
      <AskField
        label="Название нового списка"
        placeholder="Новый список…"
        submitLabel="Создать список"
        inputRef={inputRef}
        value={title}
        maxLength={TITLE_MAX}
        busy={create.isPending}
        onChange={setTitle}
        onSubmit={() => void submit()}
      />
    </>
  );
}

type OpenDialog = { kind: "share" } | { kind: "rename" } | { kind: "item"; item: TodoItem } | null;

function OpenList({ tabs, list, currentUserId }: { tabs: ReactNode; list: TodoList; currentUserId: string }) {
  const host = useHost();
  useHostBackButton(closeList);
  // The list opens from its top, wherever the overview was scrolled to.
  useLayoutEffect(() => {
    document.documentElement.scrollTop = 0;
  }, []);
  const add = useAddTodoItem();
  const update = useUpdateTodoItem();
  const removeItem = useDeleteTodoItem();
  const clearDone = useClearDoneTodoItems();
  const rename = useRenameTodoList();
  const remove = useDeleteTodoList();
  const leave = useLeaveTodoList();
  const [dialog, setDialog] = useState<OpenDialog>(null);
  const [text, setText] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);

  const path = { id: list.id };
  const hero = todoListHero(list);
  const people = todoPeopleLine(list, currentUserId);
  const open = list.items.filter((item) => !item.done);
  const done = list.items.filter((item) => item.done);

  /** Runs one change; a failure is told and leaves everything as it was. */
  async function run(what: string, action: () => Promise<unknown>): Promise<boolean> {
    try {
      await action();
      return true;
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`${what}: ${describeApiError(cause)}`);
      return false;
    }
  }

  async function submit() {
    const value = text.trim();
    if (await run("Не удалось добавить дело", () => add.mutateAsync({ params: { path }, body: { text: value } }))) {
      host.haptic("success");
      setText("");
    }
    inputRef.current?.focus();
  }

  function toggle(item: TodoItem) {
    host.haptic("selection");
    if (!item.done) {
      kubiReact(open.length === 1 ? "jump" : "hop");
    }
    void run("Не удалось отметить дело", () =>
      update.mutateAsync({ params: { path: { ...path, item_id: item.id } }, body: { done: !item.done } }),
    );
  }

  /** Deletes at once; «Вернуть» adds it again, at the end of the list. */
  async function discard(item: TodoItem) {
    const deleted = await run("Не удалось удалить дело", () =>
      removeItem.mutateAsync({ params: { path: { ...path, item_id: item.id } } }),
    );
    if (!deleted) {
      return;
    }
    const short = item.text.length > TOAST_TEXT_MAX ? `${item.text.slice(0, TOAST_TEXT_MAX)}…` : item.text;
    pushToast(`Удалено: ${short}`, { action: { label: "Вернуть", onPress: () => void restore(item) } });
  }

  async function restore(item: TodoItem) {
    await run("Не удалось вернуть дело", async () => {
      const next = await add.mutateAsync({ params: { path }, body: { text: item.text } });
      const added = next.items.filter((each) => !each.done && each.text === item.text).at(-1);
      if (item.done && added) {
        await update.mutateAsync({ params: { path: { ...path, item_id: added.id } }, body: { done: true } });
      }
    });
  }

  async function removeList() {
    const question = list.is_owner
      ? `Удалить список «${list.title}»${list.members.length > 1 ? " у всех" : ""}?`
      : `Выйти из списка «${list.title}»? Вернуть доступ сможет только владелец.`;
    if (!(await host.showConfirm(question))) {
      return;
    }
    const action = list.is_owner ? remove : leave;
    if (await run(list.is_owner ? "Не удалось удалить список" : "Не удалось выйти", () => action.mutateAsync({ params: { path } }))) {
      closeList();
    }
  }

  const menu: MenuItem[] = [
    { label: "Переименовать", onSelect: () => setDialog({ kind: "rename" }) },
    { label: list.is_owner ? "Удалить список" : "Выйти из списка", danger: true, onSelect: () => void removeList() },
  ];

  const row = (item: TodoItem) => {
    const doneBy = item.done && list.members.length > 1 ? list.members.find((member) => member.user_id === item.done_by) : null;
    return (
      <li className={item.done ? "kb-row kb-row--done todo-item" : "kb-row todo-item"} key={item.id}>
        <span className="kb-row__lead">
          <Checkbox checked={item.done} onCheckedChange={() => toggle(item)} aria-label={`Сделано: ${item.text}`} />
        </span>
        <button type="button" className="kb-row__main" tabIndex={-1} aria-hidden="true" onClick={() => toggle(item)}>
          <span className="kb-row__title kb-row__title--wrap">{item.text}</span>
          {doneBy && <span className="kb-row__sub">отметка: {doneBy.display_name}</span>}
        </button>
        <Menu
          label={`Действия: ${item.text}`}
          items={[
            { label: "Изменить", onSelect: () => setDialog({ kind: "item", item }) },
            {
              label: "Удалить",
              danger: true,
              onSelect: () => void discard(item),
            },
          ]}
        />
      </li>
    );
  };

  return (
    <>
      <HeroHeader
        above={tabs}
        title="Список дел"
        shortTitle={list.title}
        heroTitle={hero.title}
        heroText={people ? `${hero.text} · ${people}` : hero.text}
        back={
          host.isTelegram ? undefined : (
            <button type="button" className="cv-iconbtn kb-back" aria-label="Ко всем спискам" onClick={closeList}>
              <IconBack />
            </button>
          )
        }
        right={<Menu label="Действия со списком" items={menu} />}
        visual={<Kubi app="reminders" mood={hero.mood} fill={hero.fill} />}
        actions={
          list.is_owner ? (
            <HeroButton variant="white" onClick={() => setDialog({ kind: "share" })}>
              <IconUsers aria-hidden="true" />
              {people ? "Кому открыт доступ" : "Поделиться"}
            </HeroButton>
          ) : undefined
        }
      >
        <div className="kb-stack">
          {list.items.length === 0 && <EmptyState title="Дел пока нет">Впишите первое дело в поле внизу.</EmptyState>}
        </div>
        {open.length > 0 && (
          <ul className="kb-rows" aria-label="Дела">
            {open.map(row)}
          </ul>
        )}
        {done.length > 0 && (
          <>
            <h3 className="kb-group">
              Сделано · {done.length}
              <button
                type="button"
                disabled={clearDone.isPending}
                onClick={() => void run("Не удалось убрать дела", () => clearDone.mutateAsync({ params: { path } }))}
              >
                Убрать
              </button>
            </h3>
            <ul className="kb-rows" aria-label="Сделано">
              {done.map(row)}
            </ul>
          </>
        )}
      </HeroHeader>

      <AskField
        label="Новое дело"
        placeholder="Добавить дело…"
        submitLabel="Добавить дело"
        inputRef={inputRef}
        value={text}
        maxLength={TEXT_MAX}
        busy={add.isPending}
        onChange={setText}
        onSubmit={() => void submit()}
      />

      {dialog?.kind === "share" && (
        <TodoShareDialog list={list} currentUserId={currentUserId} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "rename" && (
        <TodoTextDialog
          title="Переименовать список"
          label="Название"
          initial={list.title}
          maxLength={TITLE_MAX}
          submitLabel="Сохранить"
          onSubmit={async (title) => void (await rename.mutateAsync({ params: { path }, body: { title } }))}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "item" && (
        <TodoTextDialog
          title="Изменить дело"
          label="Что сделать"
          initial={dialog.item.text}
          maxLength={TEXT_MAX}
          multiline
          submitLabel="Сохранить"
          onSubmit={async (value) =>
            void (await update.mutateAsync({ params: { path: { ...path, item_id: dialog.item.id } }, body: { text: value } }))
          }
          onClose={() => setDialog(null)}
        />
      )}
    </>
  );
}
