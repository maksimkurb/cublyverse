import { useState } from "react";

import type { WorkspaceCandidate, WorkspaceMember } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Menu, Notice, SearchField, Skeleton } from "../../ui/controls";
import { useAddWorkspaceMember, useRemoveWorkspaceMember, useWorkspaceCandidates, useWorkspaceMembers } from "./data";

import "../../ui/rows.css";

/** Name to show for a user who has neither a display name nor an e-mail. */
export function personName(person: { display_name: string; email: string }): string {
  return person.display_name || person.email || "Без имени";
}

/** A person as a row: the picture, the name, the e-mail, and one action. */
function PersonRow({ person, self, children }: { person: WorkspaceCandidate; self?: boolean; children: React.ReactNode }) {
  return (
    <li className="kb-row">
      <span className="kb-row__lead">
        <img src={person.avatar_url} alt="" loading="lazy" aria-hidden="true" />
      </span>
      <span className="kb-row__main">
        <span className="kb-row__title">{personName(person)}</span>
        {(self || person.email) && (
          <span className="kb-row__sub">{[self ? "Вы" : "", person.email].filter(Boolean).join(" · ")}</span>
        )}
      </span>
      {children}
    </li>
  );
}

/** Members of the current workspace; removal is in «⋯» and asks once. */
export function MembersList({ workspaceId, currentUserId }: { workspaceId: string; currentUserId: string }) {
  const host = useHost();
  const query = useWorkspaceMembers(workspaceId);
  const remove = useRemoveWorkspaceMember();

  async function handleRemove(member: WorkspaceMember) {
    const self = member.user_id === currentUserId;
    const question = self
      ? "Выйти из пространства? Вернуть доступ сможет только другой участник."
      : `Удалить участника «${personName(member)}»? Доступ к пространству закроется.`;
    if (!(await host.showConfirm(question))) {
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, user_id: member.user_id } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать участника: ${describeApiError(cause)}`);
    }
  }

  if (query.isPending) {
    return <Skeleton rows={2} />;
  }
  if (query.isError) {
    return (
      <Notice tone="error">
        <span>
          Не удалось загрузить участников: {describeApiError(query.error)}{" "}
          <button type="button" className="kb-link" onClick={() => void query.refetch()}>
            Повторить
          </button>
        </span>
      </Notice>
    );
  }

  return (
    <ul className="kb-rows" aria-label="Участники">
      {(query.data ?? []).map((member) => {
        const self = member.user_id === currentUserId;
        return (
          <PersonRow person={member} self={self} key={member.user_id}>
            <Menu
              label={`Действия с участником ${personName(member)}`}
              items={[{ label: self ? "Выйти" : "Удалить", danger: true, onSelect: () => void handleRemove(member) }]}
            />
          </PersonRow>
        );
      })}
    </ul>
  );
}

/** Users who can still be added to the current workspace. */
export function CandidatesSection({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const [search, setSearch] = useState("");
  const query = useWorkspaceCandidates(workspaceId, search);
  const add = useAddWorkspaceMember();
  const [busy, setBusy] = useState<string | null>(null);

  async function handleAdd(candidate: WorkspaceCandidate) {
    setBusy(candidate.user_id);
    try {
      await add.mutateAsync({ params: { path: { id: workspaceId } }, body: { user_id: candidate.user_id } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить участника: ${describeApiError(cause)}`);
    } finally {
      setBusy(null);
    }
  }

  const candidates = query.data ?? [];

  return (
    <section className="cv-form" aria-label="Добавить участника">
      <h2 className="kb-group">Добавить участника</h2>
      <SearchField label="Найти пользователя" placeholder="Имя или e-mail" value={search} onChange={setSearch} />
      <p className="cv-field__hint">Показаны те, кто уже входил в Cublyverse.</p>
      {query.isPending && <Skeleton rows={2} />}
      {query.isError && (
        <Notice tone="error">
          <span>
            Не удалось загрузить список: {describeApiError(query.error)}{" "}
            <button type="button" className="kb-link" onClick={() => void query.refetch()}>
              Повторить
            </button>
          </span>
        </Notice>
      )}
      {query.isSuccess && candidates.length === 0 && (
        <p className="cv-field__hint">
          {search.trim() ? "Никого не найдено по этому запросу." : "Некого добавить: все, кто входил, уже здесь."}
        </p>
      )}
      {candidates.length > 0 && (
        <ul className="kb-rows" aria-label="Кого можно добавить">
          {candidates.map((candidate) => (
            <PersonRow person={candidate} key={candidate.user_id}>
              <Button
                aria-label={`Добавить: ${personName(candidate)}`}
                loading={busy === candidate.user_id}
                onClick={() => void handleAdd(candidate)}
              >
                Добавить
              </Button>
            </PersonRow>
          ))}
        </ul>
      )}
    </section>
  );
}
