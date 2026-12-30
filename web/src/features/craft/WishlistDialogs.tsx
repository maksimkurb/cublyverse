import { useId, useState, type FormEvent } from "react";

import type { CraftItem, Wish, WishLink } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { AddButton, Badge, Button, Notice, Segmented, SelectField, Sheet, Skeleton, TextAreaField, TextField } from "../../ui/controls";
import { IconTrash } from "../../ui/icons";
import { kubiReact } from "../../ui/kubi/motion";
import { pushToast } from "../../ui/toasts";
import {
  useAddWishLink,
  useCraftCatalog,
  useCreateWish,
  useDeleteWish,
  useMarkWishBought,
  useRemoveWishLink,
  useUpdateWish,
} from "./data";
import { formatQty, unitDisplay, itemMeta } from "./format";
import { CheckRow, ItemRow } from "./rows";
import { SearchBar, useCraftSearch } from "./SearchBar";
import {
  PRIORITY_OPTIONS,
  WISH_STATUS_LABELS,
  WISH_STATUS_ORDER,
  isHttpURL,
  linkName,
  linkPriceLabel,
  linkStockLabel,
  wishStockLabel,
} from "./wishlist";

type WishSource = "catalog" | "text";

const SOURCES: ReadonlyArray<{ value: WishSource; label: string }> = [
  { value: "catalog", label: "Из каталога" },
  { value: "text", label: "Свободный текст" },
];

/** Props of the create dialog. */
export interface CreateWishDialogProps {
  workspaceId: string;
  onClose: () => void;
}

/** Adds a wish from the catalogue or as free text. */
export function CreateWishDialog({ workspaceId, onClose }: CreateWishDialogProps) {
  useHostBackButton(onClose);
  const host = useHost();
  const create = useCreateWish();

  const [source, setSource] = useState<WishSource>("catalog");
  const search = useCraftSearch();
  const [selected, setSelected] = useState<CraftItem | null>(null);
  const [title, setTitle] = useState("");
  const [qty, setQty] = useState("");
  const [priority, setPriority] = useState("0");
  const [note, setNote] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const catalog = useCraftCatalog(workspaceId, { q: search.q, color: search.color, limit: 20 });
  const candidates = catalog.data ?? [];
  const formId = useId();

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (source === "catalog" && !selected) {
      setError("Выберите позицию каталога.");
      host.haptic("error");
      return;
    }
    if (source === "text" && !title.trim()) {
      setError("Укажите название позиции.");
      host.haptic("error");
      return;
    }
    let wanted: number | undefined;
    if (qty.trim()) {
      const parsed = Number(qty.trim().replace(",", "."));
      if (!Number.isFinite(parsed) || parsed <= 0) {
        setError("Количество должно быть положительным.");
        host.haptic("error");
        return;
      }
      wanted = parsed;
    }
    setError(null);
    setBusy(true);
    try {
      await create.mutateAsync({
        params: { path: { id: workspaceId } },
        body: {
          catalog_item_id: source === "catalog" ? selected?.id : undefined,
          title: source === "text" ? title.trim() : undefined,
          qty_wanted: wanted,
          priority: Number(priority),
          note: note.trim(),
        },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet
      title="Новая запись"
      onClose={onClose}
      footer={
        <Button type="submit" form={formId} variant="primary" big block loading={busy}>
          Добавить
        </Button>
      }
    >
      <form id={formId} className="cv-form" onSubmit={handleSubmit} noValidate>
        {error && (
          <Notice tone="error" title="Проверьте данные">
            {error}
          </Notice>
        )}
        <Segmented label="Откуда взять позицию" value={source} options={SOURCES} onChange={setSource} />

        {source === "catalog" ? (
          <>
            <SearchBar search={search} label="Поиск в каталоге" />
            {catalog.isPending && <Skeleton rows={3} />}
            {catalog.isSuccess && candidates.length === 0 && <p className="page__state">Ничего не найдено.</p>}
            {candidates.length > 0 && (
              <ul className="kb-rows kb-rows--picture" aria-label="Позиции каталога">
                {candidates.map((item) => (
                  <ItemRow
                    key={item.id}
                    item={item}
                    sub={[itemMeta(item), `есть ${formatQty(item.stock_qty)} ${unitDisplay(item.unit)}`].filter(Boolean).join(" · ")}
                    action={{
                      label: `Выбрать: ${item.name}`,
                      pressed: selected?.id === item.id,
                      onClick: () => {
                        host.haptic("selection");
                        setSelected(item);
                      },
                    }}
                    tail={selected?.id === item.id && <Badge tone="accent">выбрано</Badge>}
                  />
                ))}
              </ul>
            )}
          </>
        ) : (
          <TextField
            label="Название"
            placeholder="Например: Лента атласная, 1 см"
            maxLength={200}
            value={title}
            onChange={(event) => setTitle(event.target.value)}
          />
        )}

        <TextField label="Сколько нужно" inputMode="decimal" mono placeholder="Необязательно" value={qty} onChange={(event) => setQty(event.target.value)} />
        <SelectField label="Приоритет" value={priority} onChange={(event) => setPriority(event.target.value)}>
          {PRIORITY_OPTIONS.map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </SelectField>
        <TextAreaField label="Заметка" placeholder="Например: на подарок" value={note} onChange={(event) => setNote(event.target.value)} />
      </form>
    </Sheet>
  );
}

/** Props of the edit dialog. */
export interface EditWishDialogProps {
  workspaceId: string;
  wish: Wish;
  onClose: () => void;
}

/** Changes an entry and manages its shop links. */
export function EditWishDialog({ workspaceId, wish, onClose }: EditWishDialogProps) {
  useHostBackButton(onClose);
  const host = useHost();
  const update = useUpdateWish();
  const remove = useDeleteWish();
  const addLink = useAddWishLink();
  const removeLink = useRemoveWishLink();

  const [qty, setQty] = useState(wish.qty_wanted != null ? String(wish.qty_wanted) : "");
  const [priority, setPriority] = useState(String(wish.priority));
  const [note, setNote] = useState(wish.note);
  const [status, setStatus] = useState(wish.status);
  const [links, setLinks] = useState<WishLink[]>(wish.links);
  const [linkFormOpen, setLinkFormOpen] = useState(false);
  const [linkURL, setLinkURL] = useState("");
  const [linkShop, setLinkShop] = useState("");
  const [linkPrice, setLinkPrice] = useState("");
  const [linkCurrency, setLinkCurrency] = useState("RUB");
  const [linkInStock, setLinkInStock] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const formId = useId();
  const about = [wish.item ? itemMeta(wish.item) : "", wish.item?.category_name ?? "", wishStockLabel(wish.item)]
    .filter(Boolean)
    .join(" · ");

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    let wanted: number | null = null;
    if (qty.trim()) {
      const parsed = Number(qty.trim().replace(",", "."));
      if (!Number.isFinite(parsed) || parsed <= 0) {
        setError("Количество должно быть положительным.");
        host.haptic("error");
        return;
      }
      wanted = parsed;
    }
    setError(null);
    setBusy(true);
    try {
      await update.mutateAsync({
        params: { path: { id: workspaceId, wish_id: wish.id } },
        body: { qty_wanted: wanted, priority: Number(priority), note: note.trim(), status },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  async function handleAddLink(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!isHttpURL(linkURL)) {
      setError("Ссылка должна начинаться с http:// или https://.");
      host.haptic("error");
      return;
    }
    let price: number | undefined;
    if (linkPrice.trim()) {
      const parsed = Number(linkPrice.trim().replace(",", "."));
      if (!Number.isFinite(parsed) || parsed < 0) {
        setError("Цена не может быть отрицательной.");
        host.haptic("error");
        return;
      }
      price = parsed;
    }
    setError(null);
    setBusy(true);
    try {
      const created = await addLink.mutateAsync({
        params: { path: { id: workspaceId, wish_id: wish.id } },
        body: {
          url: linkURL.trim(),
          shop_name: linkShop.trim() || undefined,
          price,
          currency: linkCurrency.trim() || undefined,
          in_stock: linkInStock,
        },
      });
      setLinks((previous) => [...previous, created]);
      setLinkURL("");
      setLinkShop("");
      setLinkPrice("");
      setLinkFormOpen(false);
      host.haptic("success");
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  /** A removed link is added again with the same data. */
  async function restoreLink(link: WishLink) {
    try {
      const created = await addLink.mutateAsync({
        params: { path: { id: workspaceId, wish_id: wish.id } },
        body: {
          url: link.url,
          shop_name: link.shop_name || undefined,
          price: link.price ?? undefined,
          currency: link.currency || undefined,
          in_stock: link.in_stock ?? undefined,
        },
      });
      setLinks((previous) => [...previous, created]);
    } catch (cause) {
      await host.showAlert(`Не удалось вернуть ссылку: ${describeApiError(cause)}`);
    }
  }

  async function handleRemoveLink(link: WishLink) {
    setBusy(true);
    try {
      await removeLink.mutateAsync({ params: { path: { id: workspaceId, wish_id: wish.id, link_id: link.id } } });
      setLinks((previous) => previous.filter((item) => item.id !== link.id));
      host.haptic("success");
      pushToast(`Ссылка удалена: ${linkName(link)}`, { action: { label: "Вернуть", onPress: () => void restoreLink(link) } });
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  async function handleDelete() {
    if (!(await host.showConfirm(`Удалить «${wish.title}» из закупок вместе со ссылками?`))) {
      return;
    }
    setBusy(true);
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, wish_id: wish.id } } });
      host.haptic("success");
      onClose();
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet
      title={wish.title}
      onClose={onClose}
      footer={
        <Button type="submit" form={formId} variant="primary" big block loading={busy}>
          Сохранить
        </Button>
      }
      deleteAction={{ label: "Удалить запись", onClick: () => void handleDelete(), disabled: busy }}
    >
      <div className="cv-form">
        {error && (
          <Notice tone="error" title="Проверьте данные">
            {error}
          </Notice>
        )}
        {about && <p className="cv-field__hint">{about}</p>}

        {/* The shops first: a link stays one tap away. */}
        <section className="cv-form" aria-label="Ссылки на магазины">
          {linkFormOpen ? (
            <form className="cv-form craft-extra" onSubmit={(event) => void handleAddLink(event)} noValidate>
              <TextField label="Ссылка" placeholder="https://" value={linkURL} onChange={(event) => setLinkURL(event.target.value)} />
              <TextField label="Магазин" placeholder="Название магазина" value={linkShop} onChange={(event) => setLinkShop(event.target.value)} />
              <TextField label="Цена" inputMode="decimal" mono placeholder="Необязательно" value={linkPrice} onChange={(event) => setLinkPrice(event.target.value)} />
              <TextField label="Валюта" mono value={linkCurrency} onChange={(event) => setLinkCurrency(event.target.value)} />
              <ul className="kb-rows">
                <CheckRow label="Есть в наличии" checked={linkInStock} onCheckedChange={setLinkInStock} />
              </ul>
              <Button type="submit" block loading={busy}>
                Добавить ссылку
              </Button>
            </form>
          ) : (
            <AddButton onClick={() => setLinkFormOpen(true)}>Добавить ссылку</AddButton>
          )}
          {links.length > 0 && (
            <ul className="kb-rows" aria-label="Ссылки">
              {links.map((link) => (
                <li className="kb-row" key={link.id}>
                  <a
                    className="kb-row__main"
                    href={link.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label={`${linkName(link)}: ${wish.title}`}
                    aria-describedby={`${formId}-${link.id}`}
                  >
                    <span className="kb-row__title craft-link">{linkName(link)}</span>
                    <span className="kb-row__sub" id={`${formId}-${link.id}`}>
                      {linkPriceLabel(link) && <span>{linkPriceLabel(link)}</span>}
                      {linkPriceLabel(link) && linkStockLabel(link) && " · "}
                      {linkStockLabel(link) && (
                        <span className={link.in_stock === false ? "craft-none" : undefined}>{linkStockLabel(link)}</span>
                      )}
                    </span>
                  </a>
                  <span className="kb-row__value">
                    <button
                      type="button"
                      className="cv-iconbtn"
                      aria-label={`Удалить ссылку: ${linkName(link)}`}
                      disabled={busy}
                      onClick={() => void handleRemoveLink(link)}
                    >
                      <IconTrash />
                    </button>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </section>

        <form id={formId} className="cv-form" onSubmit={handleSubmit} noValidate>
          <TextField label="Сколько нужно" inputMode="decimal" mono placeholder="Не указано" value={qty} onChange={(event) => setQty(event.target.value)} />
          <SelectField label="Приоритет" value={priority} onChange={(event) => setPriority(event.target.value)}>
            {PRIORITY_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </SelectField>
          <SelectField label="Статус" value={status} onChange={(event) => setStatus(event.target.value as Wish["status"])}>
            {WISH_STATUS_ORDER.map((value) => (
              <option key={value} value={value}>
                {WISH_STATUS_LABELS[value]}
              </option>
            ))}
          </SelectField>
          <TextAreaField label="Заметка" value={note} onChange={(event) => setNote(event.target.value)} />
        </form>
      </div>
    </Sheet>
  );
}

/** Props of the bought dialog. */
export interface BoughtDialogProps {
  workspaceId: string;
  wish: Wish;
  onClose: () => void;
}

/** Marks an entry bought and asks whether the purchase goes to the stock. */
export function BoughtDialog({ workspaceId, wish, onClose }: BoughtDialogProps) {
  useHostBackButton(onClose);
  const host = useHost();
  const bought = useMarkWishBought();
  const canStock = wish.item !== undefined && wish.item !== null;
  const [addToStock, setAddToStock] = useState(canStock);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const formId = useId();

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError(null);
    setBusy(true);
    try {
      await bought.mutateAsync({
        params: { path: { id: workspaceId, wish_id: wish.id } },
        body: { add_to_stock: canStock && addToStock },
      });
      host.haptic("success");
      kubiReact(canStock && addToStock ? "drop" : "hop");
      onClose();
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
      kubiReact("shake");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet
      title="Куплено"
      onClose={onClose}
      footer={
        <Button type="submit" form={formId} variant="primary" big block loading={busy}>
          Отметить купленным
        </Button>
      }
    >
      <form id={formId} className="cv-form" onSubmit={handleSubmit} noValidate>
        {error && (
          <Notice tone="error" title="Не получилось">
            {error}
          </Notice>
        )}
        <p className="page__state">
          «{wish.title}» перейдёт в статус «Куплено».
          {canStock && wish.qty_wanted != null && ` Количество: ${formatQty(wish.qty_wanted)} ${wish.item?.unit ?? ""}.`}
        </p>
        {canStock ? (
          <ul className="kb-rows">
            <CheckRow label="Добавить в запасы" checked={addToStock} onCheckedChange={setAddToStock} />
          </ul>
        ) : (
          <p className="page__state">Свободный текст нельзя добавить в запасы: у него нет позиции каталога.</p>
        )}
      </form>
    </Sheet>
  );
}
