// What the card of a proposal says (DESIGN_CODE §6): a question while it waits
// for an answer, a statement once answered. Pure, so every wording is tested.

import type { FoodProposal, FoodProposalOp } from "../../api/client";
import { plural } from "../../ui/plural";

export interface ProposalWords {
  /** Title while the answer is awaited. */
  ask: string;
  /** Title once applied. */
  done: string;
  /** Title once refused. */
  rejected: string;
  /** Label of the button that applies. */
  verb: string;
  /** How many changes, when they are of several kinds. */
  count: string | null;
}

type Words = Omit<ProposalWords, "count">;

const words = (ask: string, done: string, verb: string, rejected: string): Words => ({ ask, done, verb, rejected });

const PANTRY = words("Обновить «Дома»?", "«Дома» обновлено", "Обновить", "«Дома» не изменено");

const BY_KIND: Record<string, Words> = {
  "shop.add": words("Добавить в покупки?", "Добавлено в покупки", "Добавить", "Не добавлено"),
  "shop.hide": words("Убрать из покупок?", "Убрано из покупок", "Убрать", "Не убрано"),
  "shop.set_qty": words("Изменить количество?", "Количество изменено", "Изменить", "Не изменено"),
  "plan.set": words("Поставить в план?", "Поставлено в план", "Поставить", "Не поставлено"),
  "plan.clear": words("Убрать из плана?", "Убрано из плана", "Убрать", "Не убрано"),
  "pantry.upsert": PANTRY,
  "pantry.level": PANTRY,
  "feedback.set": words("Сохранить оценку?", "Оценка сохранена", "Сохранить", "Оценка не сохранена"),
};

const MEMORY = words("Запомнить?", "Запомнил", "Запомнить", "Не запомнил");
const MIXED = words("Применить изменения?", "Изменения применены", "Применить", "Не применено");

/**
 * The wording of a card with these changes. Notes to remember name the card
 * only when there is nothing else in it.
 */
export function proposalWords(
  ops: ReadonlyArray<FoodProposalOp>,
  memories: FoodProposal["memories"],
): ProposalWords {
  const kinds = new Set(ops.map((op) => BY_KIND[op.op] ?? MIXED));
  if (ops.length === 0 && memories.length > 0) {
    return { ...MEMORY, count: null };
  }
  const [only] = kinds;
  if (kinds.size === 1 && only && only !== MIXED) {
    return { ...only, count: null };
  }
  const total = ops.length + memories.length;
  // Another member sees no personal part: there may be nothing to count.
  return { ...MIXED, count: total > 0 ? `${total} ${plural(total, "изменение", "изменения", "изменений")}` : null };
}

/** The part of a proposal only its author confirms: feedback and notes. */
export function personalOps(ops: ReadonlyArray<FoodProposalOp>): FoodProposalOp[] {
  return ops.filter((op) => op.op === "feedback.set");
}

export type ProposalView =
  /** Waits for the answer. */
  | "ask"
  /** Applied by someone; the author's notes and marks still wait. */
  | "personal"
  | "applied"
  | "rejected"
  | "expired"
  | "undone";

/** Which card to show for a proposal to this person. */
export function proposalView(
  proposal: Pick<FoodProposal, "status" | "personal_status" | "apply_until">,
  isAuthor: boolean,
  now: number = Date.now(),
): ProposalView {
  const waits = isAuthor && proposal.personal_status === "pending";
  switch (proposal.status) {
    case "applied":
      return waits ? "personal" : "applied";
    case "undone":
      return waits ? "personal" : "undone";
    case "rejected":
      return "rejected";
    case "expired":
      return "expired";
    default:
      // A card from the chat carries no status: it was just made.
      return proposal.apply_until && Date.parse(proposal.apply_until) <= now ? "expired" : "ask";
  }
}

/** Title of an undone proposal, by what the undo managed to put back. */
export function undoneTitle(restored: number, skipped: number): string {
  if (skipped === 0) {
    return "Возвращено, как было";
  }
  return restored > 0 ? "Возвращено не всё" : "Вернуть не получилось";
}
