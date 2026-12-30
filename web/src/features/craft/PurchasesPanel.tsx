import { useState } from "react";

import type { Wish } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { AddButton, Button, Checkbox, EmptyState, Notice } from "../../ui/controls";
import { useWishes } from "./data";
import { Swatch } from "./Swatch";
import { itemMeta } from "./format";
import { BoughtDialog, CreateWishDialog, EditWishDialog } from "./WishlistDialogs";
import { groupWishes, linkName, linkPriceLabel, linkStockLabel, priorityChip, wishQtyLabel, wishStockLabel } from "./wishlist";

/** One wish: the box marks it bought, the name opens the editor. */
function WishRow({ wish, onEdit, onBought }: { wish: Wish; onEdit: (wish: Wish) => void; onBought: (wish: Wish) => void }) {
  const chip = priorityChip(wish.priority);
  const item = wish.item;
  const meta = [wishQtyLabel(wish), item ? itemMeta(item) : "", item?.category_name ?? "", wishStockLabel(item)].filter(Boolean).join(" · ");
  const bought = wish.status === "bought";

  return (
    <li className="kb-row wish-row">
      <span className="kb-row__lead">
        <Checkbox checked={bought} disabled={bought} onCheckedChange={() => onBought(wish)} aria-label={`Куплено: ${wish.title}`} />
      </span>
      <div className="wish-row__body">
        <button type="button" className="kb-row__main" aria-label={`Изменить: ${wish.title}`} onClick={() => onEdit(wish)}>
          <span className="kb-row__title kb-row__title--wrap">
            {wish.title}
            {chip && <span className={wish.priority >= 2 ? "badge wish-priority wish-priority--high" : "badge wish-priority"}>{chip}</span>}
          </span>
          <span className="kb-row__sub">{meta || "Количество не указано"}</span>
          {wish.note && <span className="kb-row__sub">{wish.note}</span>}
        </button>
        {wish.links.length > 0 && (
          <div className="wish-links" aria-label={`Ссылки: ${wish.title}`}>
            {wish.links.map((link) => (
              <a
                key={link.id}
                className="wish-link"
                href={link.url}
                target="_blank"
                rel="noopener noreferrer"
                aria-label={`${linkName(link)}: ${wish.title}`}
              >
                <span>{linkName(link)}</span>
                {linkPriceLabel(link) && <span className="wish-link__price">{linkPriceLabel(link)}</span>}
                {linkStockLabel(link) && (
                  <span className={link.in_stock === false ? "wish-link__stock wish-link__stock--off" : "wish-link__stock"}>
                    {linkStockLabel(link)}
                  </span>
                )}
              </a>
            ))}
          </div>
        )}
      </div>
      <span className="kb-row__value">{item && <Swatch item={item} zoomable />}</span>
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
    <section className="page__section" aria-label="Закупки">
      <AddButton onClick={() => setCreateOpen(true)}>Добавить в закупки</AddButton>
      {query.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить закупки: {describeApiError(query.error)}</span>
          <Button size="s" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {query.isSuccess && (query.data ?? []).length === 0 && (
        <EmptyState title="Список закупок пуст">
          Добавьте то, что хочется купить: позицию каталога или свободный текст, с количеством, приоритетом и ссылками на магазины.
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
    </section>
  );
}
