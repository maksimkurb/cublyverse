// Agent suggestions (DESIGN §7, story F9-4) and their cards.
//
// A card stays on the screen after the answer and says in its title what
// happened (`proposalTitles.ts`). Its state comes from the server, so it is
// right after a reopen or an answer of another member. Every op shows as a
// «было → стало» line (`describeProposalOp` in `voice.ts`), each memory with a
// «Запомню» checkbox; memories and feedback confirm only by their author.
//
// The list of pending ones rides the live stream (`proposals` snapshot
// section, `proposal` change entity in `stream.ts`) and reads the same from
// `GET /proposals?status=pending`, so MCP proposals and other members' voice
// proposals show even when voice is off.

import { useEffect, useMemo, useState } from "react";
import { useQueries } from "@tanstack/react-query";

import { AssistantCard, type CardAction, type CardState } from "../../assistant/cards/AssistantCard";
import { CardBoundary } from "../../assistant/cards/CardBoundary";
import { useOptionalUser } from "../../auth/AuthProvider";
import { api, type FoodProposal, type FoodProposalOp } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice } from "../../ui/controls";
import { plural } from "../../ui/plural";
import {
  asFoodConflict,
  useApplyFoodProposal,
  useApplyFoodProposalPersonal,
  useDropFoodProposalPersonal,
  useFoodProposal,
  useFoodProposals,
  useRejectFoodProposal,
  useUndoFoodProposal,
} from "./data";
import { personalOps, proposalView, proposalWords, undoneTitle, type ProposalView } from "./proposalTitles";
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
}

/** The card of one proposal in whatever state it is now. */
export function ProposalCard(props: ProposalCardProps) {
  return (
    <CardBoundary>
      <ProposalCardBody {...props} />
    </CardBoundary>
  );
}

/** The latest of the known versions of a proposal; on a tie the later argument. */
function newestProposal(first: FoodProposal, ...rest: (FoodProposal | null | undefined)[]): FoodProposal {
  const time = (p: FoodProposal) => Date.parse(p.updated_at ?? "") || 0;
  return rest.reduce<FoodProposal>((best, next) => (next?.id === best.id && time(next) >= time(best) ? next : best), first);
}

/** Lines of the changes, the failed step of the last apply marked. */
function ProposalOps({
  ops,
  titles,
  failedIndex,
}: {
  ops: FoodProposalOp[];
  titles: Record<string, string>;
  failedIndex: number | null;
}) {
  if (ops.length === 0) {
    return null;
  }
  return (
    <ul className="food-proposal__ops" aria-label="Было — стало">
      {groupProposalOps(ops).map((line, index) =>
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
  );
}

interface Failure {
  /** The answer that failed belongs to a question or to the undo. */
  undo: boolean;
  text: string;
}

function ProposalCardBody({ spaceId, proposal: given, currentUserId }: ProposalCardProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const query = useFoodProposal(spaceId, given.id);
  const [answered, setAnswered] = useState<FoodProposal | null>(null);
  const proposal = newestProposal(given, answered, query.data);
  const isAuthor = currentUserId !== null && proposal.author_id === currentUserId;
  const view: ProposalView = proposalView(proposal, isAuthor);
  const [skipped, setSkipped] = useState<ReadonlyArray<number>>([]);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [busy, setBusy] = useState(false);
  const titles = useProposalRecipeTitles(spaceId, proposal.ops);
  const apply = useApplyFoodProposal();
  const reject = useRejectFoodProposal();
  const applyPersonal = useApplyFoodProposalPersonal();
  const dropPersonal = useDropFoodProposalPersonal();
  const undo = useUndoFoodProposal();

  function toggleMemory(index: number, keep: boolean) {
    setSkipped((prev) => (keep ? prev.filter((seen) => seen !== index) : [...prev, index]));
  }

  async function run(isUndo: boolean, call: () => Promise<FoodProposal | undefined>) {
    setFailure(null);
    setBusy(true);
    try {
      const result = await call();
      if (result?.id) {
        setAnswered(result);
      }
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      const conflict = asFoodConflict(cause);
      setFailure({ undo: isUndo, text: conflict ? voiceErrorText(conflict.code, conflict.message) : describeApiError(cause) });
      // It may have been answered elsewhere, or the reason is stored with it.
      void query.refetch();
    } finally {
      setBusy(false);
    }
  }

  const path = { params: { path: { id: spaceId, pid: proposal.id } } };
  const body = { skip_memories: [...skipped] };
  const answer = (label: string, call: () => Promise<FoodProposal | undefined>): CardAction => ({
    label,
    loading: busy,
    disabled: busy || !online,
    onClick: () => void run(false, call),
  });
  const refuse = (call: () => Promise<FoodProposal | undefined>): CardAction => ({
    ...answer("Не надо", call),
    loading: false,
  });
  const undoAction: CardAction = {
    label: "Вернуть",
    variant: "outline",
    loading: busy,
    disabled: busy || !online,
    onClick: () => void run(true, () => undo.mutateAsync(path)),
  };

  const words = proposalWords(proposal.ops, proposal.memories);
  const skippedRows = proposal.undo_skipped ?? [];
  const meta = `${proposal.author_name || "Участник"} · ${sourceLabel(proposal.source)}`;
  const counted = words.count ? `${words.count} · ${meta}` : meta;
  let state: CardState = { state: "ask" };
  let title = words.ask;
  let subtitle = counted;
  let actions: CardAction[] = [];
  let ops = proposal.ops;
  switch (view) {
    case "ask":
      actions = [
        answer(words.verb, () => apply.mutateAsync({ ...path, body })),
        refuse(() => reject.mutateAsync(path)),
      ];
      break;
    case "personal": {
      ops = personalOps(proposal.ops);
      const own = proposalWords(ops, proposal.memories);
      title = own.ask;
      subtitle = proposal.status === "undone" ? "Остальное возвращено, как было" : "Остальное уже применено";
      actions = [
        answer(own.verb, () => applyPersonal.mutateAsync({ ...path, body })),
        refuse(() => dropPersonal.mutateAsync(path)),
      ];
      break;
    }
    case "applied":
      state = { state: "done" };
      title = words.done;
      actions = proposal.can_undo ? [undoAction] : [];
      break;
    case "rejected":
      state = { state: "done", mark: "cancelled" };
      title = words.rejected;
      subtitle = "Ничего не изменилось";
      break;
    case "expired":
      state = { state: "done", mark: "cancelled" };
      title = "Предложение устарело";
      subtitle = "Ничего не изменилось";
      break;
    case "undone":
      state = { state: "done", mark: proposal.undo_restored === 0 && skippedRows.length > 0 ? "cancelled" : "undone" };
      title = undoneTitle(proposal.undo_restored, skippedRows.length);
      subtitle = meta;
      actions = proposal.can_undo ? [undoAction] : [];
      break;
  }

  const waiting = view === "ask" || view === "personal";
  const stored = view === "ask" && proposal.error?.code ? proposal.error : null;
  const failed = failure && (failure.undo ? view !== "undone" || proposal.can_undo : waiting) ? failure : null;
  const reason = failed && !failed.undo
    ? failed.text
    : stored
      ? `${voiceErrorText(stored.code, stored.reason)}${stored.reason ? ` ${stored.reason}` : ""}`
      : null;

  return (
    <AssistantCard {...state} title={title} subtitle={subtitle} actions={actions}>
      <div className="food-proposal">
        {proposal.explanation && <p className="food-proposal__reply">{proposal.explanation}</p>}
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

        <ProposalOps ops={ops} titles={titles} failedIndex={view === "ask" ? (proposal.error?.op_index ?? null) : null} />

        {waiting && proposal.memories.length > 0 && (
          <fieldset className="food-proposal__memories">
            <legend className="cv-field__label">Запомню</legend>
            {proposal.memories.map((memory, index) => (
              <label key={index} className="food-check">
                <Checkbox
                  checked={!skipped.includes(index)}
                  onCheckedChange={(keep) => toggleMemory(index, keep)}
                  aria-label={`Запомнить: ${memory.text}`}
                />
                <span>{memory.text}</span>
              </label>
            ))}
          </fieldset>
        )}

        {view === "undone" && skippedRows.length > 0 && (
          <p className="page__state">
            {plural(skippedRows.length, "Эту строку уже меняли после", "Эти строки уже меняли после", "Эти строки уже меняли после")}
            : {skippedRows.join(", ")}
          </p>
        )}
        {view === "undone" && proposal.can_undo && <p className="page__state">Заметки и оценка пока сохранены.</p>}
        {view === "personal" && proposal.status === "applied" && proposal.can_undo && (
          <button type="button" className="kb-link" disabled={busy || !online} onClick={undoAction.onClick}>
            Вернуть изменения
          </button>
        )}

        {reason && (
          <Notice tone="error" title="Не получилось">
            <span>Ничего не изменилось. {reason}</span>
          </Notice>
        )}
        {failed?.undo && (
          <Notice tone="error" title="Не получилось вернуть">
            <span>{failed.text}</span>
          </Notice>
        )}
        {!online && actions.length > 0 && <p className="page__state">Нужна сеть: без неё не ответить.</p>}
      </div>
    </AssistantCard>
  );
}

/** Adds the pending ones to the cards already on the screen, newest data first. */
function keepSeen(seen: FoodProposal[], pending: FoodProposal[]): FoodProposal[] {
  const fresh = new Map(pending.map((p) => [p.id, p]));
  const kept = seen.map((p) => fresh.get(p.id) ?? p);
  const known = new Set(seen.map((p) => p.id));
  return [...kept, ...pending.filter((p) => !known.has(p.id))];
}

/**
 * Pending proposals of the space with the confirmation card; an answered one
 * stays until the screen closes, with its result. Shows without voice too:
 * MCP proposals and other members' voice proposals land here.
 */
export function ProposalsSection({ workspaceId }: { workspaceId: string }) {
  const proposals = useFoodProposals(workspaceId);
  const currentUserId = useOptionalUser()?.id ?? null;
  const pending = useMemo(() => proposals.data?.items ?? [], [proposals.data]);
  const [seen, setSeen] = useState<{ space: string; items: FoodProposal[] }>({ space: workspaceId, items: [] });
  const items = useMemo(
    () => keepSeen(seen.space === workspaceId ? seen.items : [], pending),
    [seen, pending, workspaceId],
  );

  useEffect(() => {
    setSeen((prev) =>
      prev.space === workspaceId && prev.items.length === items.length && prev.items.every((p, i) => p === items[i])
        ? prev
        : { space: workspaceId, items },
    );
  }, [items, workspaceId]);

  if (items.length === 0 && proposals.isPending) {
    return (
      <p className="page__state" role="status">
        Загружаю предложения…
      </p>
    );
  }
  if (items.length === 0 && proposals.isError) {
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
      <h2 className="page__subtitle">{pending.length > 0 ? `Предложения (${pending.length})` : "Предложения"}</h2>
      <ul className="card-list" aria-label="Список предложений">
        {items.map((proposal) => (
          <li key={proposal.id}>
            <ProposalCard spaceId={workspaceId} proposal={proposal} currentUserId={currentUserId} />
          </li>
        ))}
      </ul>
    </section>
  );
}
