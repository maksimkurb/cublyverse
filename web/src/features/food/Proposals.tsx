// Pending agent suggestions (DESIGN §7, story F9-4).
//
// The list rides the live stream (`proposals` snapshot section, `proposal`
// change entity in `stream.ts`) and reads the same from
// `GET /proposals?status=pending`, so MCP proposals and other members' voice
// proposals show even when voice is off. The confirmation card renders every
// op as a «было → стало» line (`describeProposalOp` in `voice.ts`), each
// memory with a «Запомню» checkbox and the personal part for the author.

import { useMemo, useState } from "react";
import { useQueries } from "@tanstack/react-query";

import { CardBoundary } from "../../assistant/cards/CardBoundary";
import { useOptionalUser } from "../../auth/AuthProvider";
import { api, type FoodProposal, type FoodProposalOp } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice } from "../../ui/controls";
import {
  asFoodConflict,
  useApplyFoodProposal,
  useApplyFoodProposalPersonal,
  useDropFoodProposalPersonal,
  useFoodProposals,
  useRejectFoodProposal,
  type FoodProposalApplyBody,
} from "./data";
import { describeProposalOp, useVoiceOnline, voiceErrorText } from "./voice";

/** Recipe titles of every dish a proposal touches, for the «было → стало» lines. */
export function useProposalRecipeTitles(spaceId: string, ops: FoodProposalOp[]): Record<string, string> {
  const ids = useMemo(() => {
    const seen = new Set<string>();
    for (const op of ops) {
      if (op.recipe_id) {
        seen.add(op.recipe_id);
      }
      if (op.expect_recipe_id) {
        seen.add(op.expect_recipe_id);
      }
    }
    return [...seen];
  }, [ops]);
  const results = useQueries({
    queries: ids.map((rid) => ({
      // Own key: the recipe card query uses the generated ["get", path, …] key for
      // the full card, and sharing it would hand a title string to the card view.
      queryKey: ["food-recipe-title", spaceId, rid],
      queryFn: async (): Promise<string | null> => {
        const { data, error } = await api.GET("/workspaces/{id}/food/recipes/{rid}", {
          params: { path: { id: spaceId, rid } },
        });
        if (error || !data) {
          return null;
        }
        return data.title || null;
      },
      staleTime: 60_000,
      retry: false,
      enabled: spaceId !== "",
    })),
  });
  return useMemo(() => {
    const titles: Record<string, string> = {};
    results.forEach((result, index) => {
      if (result.data) {
        const id = ids[index];
        if (id) {
          titles[id] = result.data;
        }
      }
    });
    return titles;
  }, [results, ids]);
}

function sourceLabel(source: string): string {
  return source === "mcp" ? "агент" : "голосом";
}

/** One op as a «было → стало» line; a failed op of the last apply is marked. */
function OpLine({ op, titles, failed }: { op: FoodProposalOp; titles: Record<string, string>; failed: boolean }) {
  return (
    <li className="food-proposal__op">
      <span>{describeProposalOp(op, titles)}</span>
      {failed && <span className="food-proposal__opfail"> — здесь ошибка</span>}
    </li>
  );
}

type OpLineGroup =
  | { kind: "single"; op: FoodProposalOp; index: number }
  | { kind: "shop"; names: string[]; indexes: number[] };

/** Groups consecutive shop.add ops into one «Купить:» line of badges; every
 * other op keeps its own line. */
function groupProposalOps(ops: ReadonlyArray<FoodProposalOp>): OpLineGroup[] {
  const out: OpLineGroup[] = [];
  ops.forEach((op, index) => {
    const last = out[out.length - 1];
    if (op.op === "shop.add") {
      const name = op.name ?? "позиция";
      if (last && last.kind === "shop") {
        last.names.push(name);
        last.indexes.push(index);
        return;
      }
      out.push({ kind: "shop", names: [name], indexes: [index] });
      return;
    }
    out.push({ kind: "single", op, index });
  });
  return out;
}

export interface ProposalCardProps {
  spaceId: string;
  proposal: FoodProposal;
  currentUserId: string | null;
  /** Called after apply/reject so sheets can close. */
  onResolved?: () => void;
}

/**
 * Confirmation card of one pending proposal: transcript, reply, «было →
 * стало» ops, «Запомню» memories with checkboxes and apply/reject. The
 * personal part (memories, feedback) confirms separately for the author.
 */
export function ProposalCard(props: ProposalCardProps) {
  return (
    <CardBoundary>
      <ProposalCardBody {...props} />
    </CardBoundary>
  );
}

function ProposalCardBody({ spaceId, proposal, currentUserId, onResolved }: ProposalCardProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const isAuthor = currentUserId !== null && proposal.author_id === currentUserId;
  const [skipped, setSkipped] = useState<ReadonlyArray<number>>([]);
  const [failed, setFailed] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const titles = useProposalRecipeTitles(spaceId, proposal.ops);
  const apply = useApplyFoodProposal();
  const reject = useRejectFoodProposal();
  const applyPersonal = useApplyFoodProposalPersonal();
  const dropPersonal = useDropFoodProposalPersonal();

  const unchecked = (index: number) => skipped.includes(index);

  function toggleMemory(index: number, keep: boolean) {
    setSkipped((prev) => (keep ? prev.filter((seen) => seen !== index) : [...prev, index]));
  }

  function failureMessage(cause: unknown): string {
    const conflict = asFoodConflict(cause);
    return conflict ? voiceErrorText(conflict.code, conflict.message) : describeApiError(cause);
  }

  async function run(label: string, call: (body: FoodProposalApplyBody) => Promise<unknown>) {
    if (!online) {
      await host.showAlert("Нужна сеть: без неё предложение не применить.");
      return;
    }
    setFailed(null);
    setBusy(true);
    try {
      await call({ skip_memories: [...skipped] });
      host.haptic("success");
      onResolved?.();
    } catch (cause) {
      host.haptic("error");
      const message = failureMessage(cause);
      setFailed(message);
      await host.showAlert(`${label}: ${message}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleReject() {
    if (!(await host.showConfirm("Отклонить предложение? Ничего не изменится."))) {
      return;
    }
    if (!online) {
      await host.showAlert("Нужна сеть: без неё предложение не отклонить.");
      return;
    }
    setFailed(null);
    setBusy(true);
    try {
      await reject.mutateAsync({ params: { path: { id: spaceId, pid: proposal.id } } });
      host.haptic("success");
      onResolved?.();
    } catch (cause) {
      host.haptic("error");
      setFailed(failureMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function handleDropPersonal() {
    if (!(await host.showConfirm("Не запоминать эти заметки?"))) {
      return;
    }
    if (!online) {
      await host.showAlert("Нужна сеть.");
      return;
    }
    setFailed(null);
    setBusy(true);
    try {
      await dropPersonal.mutateAsync({ params: { path: { id: spaceId, pid: proposal.id } } });
      host.haptic("success");
      onResolved?.();
    } catch (cause) {
      host.haptic("error");
      setFailed(failureMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  const failedIndex = proposal.error?.op_index ?? null;
  const showPersonal = proposal.personal_status === "pending" && isAuthor;

  return (
    <article className="card food-proposal" aria-label={`Предложение: ${proposal.explanation}`}>
      <p className="food-proposal__meta">
        {proposal.author_name || "Участник"} · {sourceLabel(proposal.source)}
      </p>
      <p className="food-proposal__reply">{proposal.explanation}</p>
      {proposal.transcript && (
        // The transcript is context, not the point: collapsed by default,
        // unfolded on demand, styled like the speaker's own message.
        <details className="food-proposal__transcript">
          <summary className="food-proposal__transcript-summary">Расшифровка</summary>
          <div className="food-proposal__said">
            <span className="food-proposal__avatar" aria-hidden="true">
              {(proposal.author_name || "У").trim().charAt(0).toUpperCase()}
            </span>
            <p className="food-proposal__bubble">{proposal.transcript}</p>
          </div>
        </details>
      )}

      {proposal.ops.length > 0 && (
        <ul className="food-proposal__ops" aria-label="Было — стало">
          {groupProposalOps(proposal.ops).map((line, index) =>
            line.kind === "shop" ? (
              <li key={index} className="food-proposal__op food-proposal__op--shop">
                <span className="food-proposal__oplabel">Купить:</span>
                {line.names.map((name, badge) => (
                  <span key={badge} className="food-step__qty">
                    {name}
                  </span>
                ))}
                {line.indexes.some((opIndex) => opIndex === failedIndex) && (
                  <span className="food-proposal__opfail"> — здесь ошибка</span>
                )}
              </li>
            ) : (
              <OpLine key={index} op={line.op} titles={titles} failed={failedIndex === line.index} />
            ),
          )}
        </ul>
      )}

      {proposal.memories.length > 0 && (
        <fieldset className="food-proposal__memories">
          <legend className="cv-field__label">Запомню</legend>
          {proposal.memories.map((memory, index) => (
            <label key={index} className="food-check">
              <Checkbox checked={!unchecked(index)} onCheckedChange={(keep) => toggleMemory(index, keep)} aria-label={`Запомнить: ${memory.text}`} />
              <span>{memory.text}</span>
            </label>
          ))}
        </fieldset>
      )}

      {proposal.error?.code && (
        <Notice tone="error" title="Не удалось применить">
          <span>
            {voiceErrorText(proposal.error.code, proposal.error.reason)}
            {proposal.error.reason ? ` ${proposal.error.reason}` : ""}
          </span>
        </Notice>
      )}
      {failed && (
        <Notice tone="error" title="Не удалось">
          <span>{failed}</span>
          <Button size="s" variant="ghost" onClick={() => setFailed(null)}>
            Скрыть
          </Button>
        </Notice>
      )}

      <div className="food-dialog__actions">
        <Button size="s" variant="primary" loading={busy} disabled={!online} onClick={() => void run("Не удалось применить", (body) => apply.mutateAsync({ params: { path: { id: spaceId, pid: proposal.id } }, body }))}>
          Применить
        </Button>
        <Button size="s" disabled={busy || !online} onClick={() => void handleReject()}>
          Отклонить
        </Button>
      </div>
      {!online && <p className="page__state">Нужна сеть: без неё предложение не применить.</p>}

      {showPersonal && (
        <section className="food-proposal__personal" aria-label="Личная часть">
          <h3 className="page__subtitle">Подтвердите заметки</h3>
          <p className="page__state">Общая часть уже применена другим участником. Заметки и оценки — ваши: подтвердите или отклоните.</p>
          <div className="food-dialog__actions">
            <Button
              size="s"
              loading={busy}
              disabled={!online}
              onClick={() => void run("Не удалось подтвердить заметки", (body) => applyPersonal.mutateAsync({ params: { path: { id: spaceId, pid: proposal.id } }, body }))}
            >
              Подтвердить заметки
            </Button>
            <Button size="s" variant="ghost" disabled={busy || !online} onClick={() => void handleDropPersonal()}>
              Не запоминать
            </Button>
          </div>
        </section>
      )}
    </article>
  );
}

/**
 * Pending proposals of the space with the confirmation card. Shows without
 * voice too: MCP proposals and other members' voice proposals land here.
 */
export function ProposalsSection({ workspaceId }: { workspaceId: string }) {
  const proposals = useFoodProposals(workspaceId);
  const currentUserId = useOptionalUser()?.id ?? null;
  const items = useMemo(() => proposals.data?.items ?? [], [proposals.data]);

  if (proposals.isPending) {
    return (
      <p className="page__state" role="status">
        Загружаю предложения…
      </p>
    );
  }
  if (proposals.isError) {
    return (
      <Notice tone="error" title="Предложения">
        <span>Не удалось загрузить предложения: {describeApiError(proposals.error)}</span>
        <Button size="s" onClick={() => void proposals.refetch()}>
          Повторить
        </Button>
      </Notice>
    );
  }
  if (items.length === 0) {
    return null;
  }
  return (
    <section aria-label="Предложения">
      <h2 className="page__subtitle">Предложения ({items.length})</h2>
      <ul className="card-list" aria-label="Ожидающие предложения">
        {items.map((proposal) => (
          <li key={proposal.id}>
            <ProposalCard spaceId={workspaceId} proposal={proposal} currentUserId={currentUserId} />
          </li>
        ))}
      </ul>
    </section>
  );
}
