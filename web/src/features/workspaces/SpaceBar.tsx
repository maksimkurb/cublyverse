import { useState, type FormEvent } from "react";

import { describeApiError } from "../../api/errors";
import { useAuth } from "../../auth/AuthProvider";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { AddButton, Button, Notice, Sheet, Skeleton, TextField } from "../../ui/controls";
import { IconCheck, IconUsers } from "../../ui/icons";
import { SPACE_APPS, type SpaceApp } from "./apps";
import { useCreateWorkspace, useDeleteWorkspace } from "./data";
import type { CurrentWorkspace } from "./selection";
import { CandidatesSection, MembersList } from "./SpaceMembers";
import { TemplatePicker, type WarehouseTemplate } from "./TemplatePicker";
import { CreateWorkspaceDialog, RenameWorkspaceDialog } from "./WorkspaceDialogs";

import "../../ui/rows.css";

/** Props of the space control of a mini-app. */
export interface SpaceBarProps {
  app: SpaceApp;
  space: CurrentWorkspace;
}

/**
 * The button with the current space, made to sit next to the title of a
 * mini-app. It opens switching and sharing; without a space it renders nothing.
 */
export function SpaceButton({ app, space, iconOnly = false }: SpaceBarProps & { iconOnly?: boolean }) {
  const [open, setOpen] = useState(false);
  const { current } = space;
  if (!current) {
    return null;
  }
  if (iconOnly) {
    return (
      <>
        <button
          type="button"
          className="cv-iconbtn"
          aria-label={`Пространство: ${current.name}. Переключить и настроить`}
          onClick={() => setOpen(true)}
        >
          <IconUsers />
        </button>
        {open && <SpaceSheet app={app} space={space} onClose={() => setOpen(false)} />}
      </>
    );
  }
  return (
    <>
      <Button
        className="space-button"
        aria-label={`Пространство: ${current.name}. Переключить и настроить`}
        onClick={() => setOpen(true)}
      >
        <IconUsers />
        <span className="space-button__name">{current.name}</span>
        <span aria-hidden="true">▾</span>
      </Button>
      {open && <SpaceSheet app={app} space={space} onClose={() => setOpen(false)} />}
    </>
  );
}

/**
 * What stands in place of a mini-app that has no space yet: loading, the error,
 * or the onboarding. With spaces it renders nothing.
 */
export function SpaceState({ app, space }: SpaceBarProps) {
  const { query, workspaces } = space;

  if (query.isPending) {
    return <Skeleton rows={3} />;
  }
  if (query.isError) {
    return (
      <div className="kb-stack">
        <Notice tone="error">
          <span>
            Не удалось загрузить пространства: {describeApiError(query.error)}{" "}
            <button type="button" className="kb-link" onClick={() => void query.refetch()}>
              Повторить
            </button>
          </span>
        </Notice>
      </div>
    );
  }
  return workspaces.length === 0 ? <Onboarding app={app} space={space} /> : null;
}

/** First visit of a mini-app: create the first space. */
function Onboarding({ app, space }: SpaceBarProps) {
  const host = useHost();
  const create = useCreateWorkspace();
  const [name, setName] = useState(app === "food" ? "Семья" : "Личное");
  const [template, setTemplate] = useState<WarehouseTemplate>("craft");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setError("Название не может быть пустым.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const created = await create.mutateAsync({ body: { app, name: trimmed, ...(app === "warehouse" ? { template } : {}) } });
      space.select(created.id);
      host.haptic("success");
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="kb-stack" onSubmit={handleSubmit} noValidate aria-label="Создание пространства">
      <h2 className="cv-sheet__title">Создайте пространство</h2>
      <p className="cv-field__hint">{SPACE_APPS[app].onboarding}</p>
      {error && <Notice tone="error">{error}</Notice>}
      <TextField label="Название" maxLength={80} value={name} onChange={(event) => setName(event.target.value)} />
      {app === "warehouse" && <TemplatePicker value={template} onChange={setTemplate} />}
      <Button type="submit" variant="primary" big block loading={busy}>
        Начать
      </Button>
    </form>
  );
}

/**
 * Space switching, members and the settings of the current space, without a
 * chrome of its own. Shared by the space sheet (craft, reminders) and by
 * pages that host the controls inline (food «Семья и участники»): pass
 * `onClose` to wrap the body in the «Пространство» sheet and close it after a
 * deletion; omit it to render the body in place. Create/rename dialogs
 * replace the body while open either way (one sheet at a time).
 */
export function SpaceControls({ app, space, onClose }: SpaceBarProps & { onClose?: () => void }) {
  const host = useHost();
  const { user } = useAuth();
  const remove = useDeleteWorkspace();
  const [dialog, setDialog] = useState<"create" | "rename" | null>(null);
  const [deleting, setDeleting] = useState(false);
  const current = space.current;

  async function handleDelete() {
    if (!current) {
      return;
    }
    if (!(await host.showConfirm(`Удалить пространство «${current.name}»? Всё, что в нём есть, удалится без возврата.`))) {
      return;
    }
    setDeleting(true);
    try {
      await remove.mutateAsync({ params: { path: { id: current.id } } });
      host.haptic("success");
      onClose?.();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить пространство: ${describeApiError(cause)}`);
    } finally {
      setDeleting(false);
    }
  }

  if (!current) {
    return null;
  }

  // One sheet at a time: the dialog replaces the body while it is open.
  if (dialog === "create") {
    return (
      <CreateWorkspaceDialog
        app={app}
        onClose={() => setDialog(null)}
        onCreated={(created) => {
          space.select(created.id);
          setDialog(null);
        }}
      />
    );
  }
  if (dialog === "rename") {
    return <RenameWorkspaceDialog workspace={current} onClose={() => setDialog(null)} />;
  }

  const body = (
    <div className="cv-form">
      <ul className="kb-rows" aria-label="Мои пространства">
        {space.workspaces.map((item) => (
          <li className="kb-row" key={item.id}>
            <button
              type="button"
              className="kb-row__main"
              aria-pressed={item.id === current.id}
              onClick={() => {
                host.haptic("selection");
                space.select(item.id);
              }}
            >
              <span className="kb-row__title">{item.name}</span>
            </button>
            {item.id === current.id && (
              <span className="kb-row__value">
                <IconCheck />
              </span>
            )}
          </li>
        ))}
      </ul>
      <AddButton onClick={() => setDialog("create")}>Новое пространство</AddButton>

      <section className="cv-form" aria-label={`Настройки: ${current.name}`}>
        <h2 className="kb-group">Участники «{current.name}»</h2>
        <p className="cv-field__hint">{SPACE_APPS[app].sharing}</p>
        <MembersList key={current.id} workspaceId={current.id} currentUserId={user.id} />
        <CandidatesSection key={`c-${current.id}`} workspaceId={current.id} />
      </section>
    </div>
  );

  const rename = <Button block onClick={() => setDialog("rename")}>Переименовать</Button>;

  // In a window the two actions stand at its bottom, inline after the body.
  return onClose ? (
    <Sheet
      title="Пространство"
      onClose={onClose}
      footer={rename}
      deleteAction={{ label: "Удалить пространство", onClick: () => void handleDelete(), loading: deleting }}
    >
      {body}
    </Sheet>
  ) : (
    <div className="kb-stack">
      {body}
      {rename}
      <button type="button" className="kb-link kb-link--danger" disabled={deleting} onClick={() => void handleDelete()}>
        Удалить пространство
      </button>
    </div>
  );
}

/** Switching, members and the settings of the current space, in a sheet. */
function SpaceSheet({ app, space, onClose }: SpaceBarProps & { onClose: () => void }) {
  useHostBackButton(onClose);
  return <SpaceControls app={app} space={space} onClose={onClose} />;
}
