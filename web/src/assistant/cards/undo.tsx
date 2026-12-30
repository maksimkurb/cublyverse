// «Вернуть» of the cards that wrote something: the button, what it left alone,
// and the wish-list writes made from a card.

import { useState, type ReactNode } from "react";

import { api } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useDeleteWish } from "../../features/craft/data";
import { useHost } from "../../host/HostContext";
import type { CardAction } from "./AssistantCard";

export interface UndoOutcome {
  restored: number;
  /** Names of what was left alone because it changed since. */
  skipped: string[];
}

export interface CardUndo {
  /** Set once the undo ran; the card then says it was put back. */
  outcome: UndoOutcome | null;
  error: string;
  action: CardAction;
}

/** The state of the «Вернуть» button of a done card. */
export function useCardUndo(revert: () => Promise<UndoOutcome>): CardUndo {
  const host = useHost();
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<UndoOutcome | null>(null);
  const [error, setError] = useState("");

  async function run() {
    setBusy(true);
    setError("");
    try {
      setOutcome(await revert());
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(describeApiError(cause));
    } finally {
      setBusy(false);
    }
  }

  return {
    outcome,
    error,
    action: { label: "Вернуть", variant: "outline", loading: busy, disabled: busy, onClick: () => void run() },
  };
}

/** Why something stayed as it is after «Вернуть». */
export function UndoNotes({ undo }: { undo: CardUndo }): ReactNode {
  const skipped = undo.outcome?.skipped ?? [];
  return (
    <>
      {skipped.length > 0 && <p className="cv-card__note">Уже меняли после этого: {skipped.join(", ")}</p>}
      {undo.error && (
        <p className="cv-card__note" role="alert">
          Не получилось вернуть: {undo.error}
        </p>
      )}
    </>
  );
}

/** A wish a card created: known by its id, else by the catalogue item. */
export interface AddedWish {
  id?: string;
  itemId?: string;
  title: string;
}

/** Removes the wishes a card just created, if they are still only «wanted». */
export function useRevertWishes(workspaceId: string): (added: AddedWish[]) => Promise<UndoOutcome> {
  const remove = useDeleteWish();
  return async (added) => {
    const { data, error } = await api.GET("/workspaces/{id}/wishlist", {
      params: { path: { id: workspaceId }, query: { status: "all" } },
    });
    if (error || !data) {
      throw error ?? new Error("Нет ответа сервера.");
    }
    const outcome: UndoOutcome = { restored: 0, skipped: [] };
    for (const entry of added) {
      const wish = entry.id
        ? data.find((w) => w.id === entry.id)
        : (data.find((w) => w.catalog_item_id === entry.itemId && w.status === "wanted") ??
          data.find((w) => w.catalog_item_id === entry.itemId));
      if (!wish) {
        continue; // already removed
      }
      if (wish.status !== "wanted") {
        outcome.skipped.push(entry.title);
        continue;
      }
      await remove.mutateAsync({ params: { path: { id: workspaceId, wish_id: wish.id } } });
      outcome.restored += 1;
    }
    return outcome;
  };
}

/**
 * A button of a data card that adds to the wish list. Once pressed the card
 * says how many were added and offers «Вернуть».
 */
export function useWishlistWrite(
  workspaceId: string,
  label: string,
  add: () => Promise<AddedWish[]>,
): { action: CardAction; status: ReactNode } {
  const host = useHost();
  const revert = useRevertWishes(workspaceId);
  const [added, setAdded] = useState<AddedWish[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState("");

  async function write() {
    setBusy(true);
    try {
      const made = await add();
      setAdded(made);
      setNote(made.length > 0 ? `Добавлено в закупки: ${made.length}` : "Всё это уже есть в закупках");
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить в закупки: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  async function undo(made: AddedWish[]) {
    setBusy(true);
    try {
      const { skipped } = await revert(made);
      setAdded(null);
      setNote(skipped.length > 0 ? `Возвращено не всё. Уже меняли: ${skipped.join(", ")}` : "Возвращено, как было");
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не получилось вернуть: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  const action: CardAction =
    added && added.length > 0
      ? { label: "Вернуть", variant: "outline", loading: busy, disabled: busy, onClick: () => void undo(added) }
      : { label, loading: busy, disabled: busy || added !== null, onClick: () => void write() };
  return {
    action,
    // Always in place, so a screen reader hears what appears in it.
    status: <div role="status">{note && <p className="cv-card__note">{note}</p>}</div>,
  };
}
