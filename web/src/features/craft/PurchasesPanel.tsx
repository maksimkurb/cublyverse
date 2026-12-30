import { useId, useState } from "react";

import type { Wish } from "../../api/client";
import { AddButton, Badge, Checkbox, EmptyState, Skeleton } from "../../ui/controls";
import { plural } from "../../ui/plural";
import { useWishes } from "./data";
import { LoadError } from "./LoadError";
import { Swatch } from "./Swatch";
import { BoughtDialog, CreateWishDialog, EditWishDialog } from "./WishlistDialogs";
import { groupWishes, priorityChip, wishQtyLabel } from "./wishlist";

/** One wish: the box marks it bought, the name opens the editor. */
function WishRow({ wish, onEdit, onBought }: { wish: Wish; onEdit: (wish: Wish) => void; onBought: (wish: Wish) => void }) {
  const id = useId();
  const chip = priorityChip(wish.priority);
  const shops = wish.links.length;
  const meta = [wishQtyLabel(wish), shops > 0 ? `${shops} ${plural(shops, "магазин", "магазина", "магазинов")}` : ""]
    .filter(Boolean)
    .join(" · ");
  const bought = wish.status === "bought";

  return (
    <li className="kb-row">
      <span className="kb-row__lead">
        <Checkbox checked={bought} disabled={bought} onCheckedChange={() => onBought(wish)} aria-label={`Куплено: ${wish.title}`} />
      </span>
      <button
        type="button"
        className="kb-row__main"
        aria-label={`Изменить: ${wish.title}`}
        aria-describedby={chip || meta ? id : undefined}
        onClick={() => onEdit(wish)}
      >
        {/* A free-text title is written by a person, so it is not cut off. */}
        <span className={wish.item ? "kb-row__title" : "kb-row__title kb-row__title--wrap"}>{wish.title}</span>
        {(chip || meta) && (
          <span className="kb-row__sub" id={id}>
            {chip && <Badge tone={wish.priority >= 2 ? "warn" : "accent"}>{chip.toLowerCase()}</Badge>}
            {chip && meta && " "}
            {meta}
          </span>
        )}
      </button>
      {wish.item && (
        <span className="kb-row__value">
          <Swatch item={wish.item} zoomable />
        </span>
      )}
    </li>
  );
}

/** «Закупки»: what the workspace wants to buy, grouped by status. */
export default function PurchasesPanel({ workspaceId }: { workspaceId: string }) {
  const query = useWishes(workspaceId, "all");
  const [editing, setEditing] = useState<Wish | null>(null);
  const [buying, setBuying] = useState<Wish | null>(null);
  const [createOpen, setCreateOpen] = useState(false);

  const groups = groupWishes(query.data ?? []);

  return (
    <>
      <div className="kb-stack">
        <AddButton onClick={() => setCreateOpen(true)}>Добавить в закупки</AddButton>
      </div>
      {query.isPending && <Skeleton rows={3} />}
      {query.isError && (
        <div className="kb-stack">
          <LoadError what="закупки" error={query.error} onRetry={() => void query.refetch()} />
        </div>
      )}
      {query.isSuccess && (query.data ?? []).length === 0 && (
        <EmptyState title="Список закупок пуст">
          Нажмите «Добавить в закупки»: позиция каталога или свои слова, с количеством, приоритетом и ссылками на магазины.
        </EmptyState>
      )}

      {groups.map((group) => (
        <section key={group.status} aria-label={group.label}>
          <h2 className="kb-group">{group.label}</h2>
          <ul className="kb-rows" aria-label={group.label}>
            {group.wishes.map((wish) => (
              <WishRow key={wish.id} wish={wish} onEdit={setEditing} onBought={setBuying} />
            ))}
          </ul>
        </section>
      ))}

      {createOpen && <CreateWishDialog workspaceId={workspaceId} onClose={() => setCreateOpen(false)} />}
      {editing && <EditWishDialog workspaceId={workspaceId} wish={editing} onClose={() => setEditing(null)} />}
      {buying && <BoughtDialog workspaceId={workspaceId} wish={buying} onClose={() => setBuying(null)} />}
    </>
  );
}
