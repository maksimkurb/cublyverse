// Ready cards of the craft warehouse tools: stock checks, the wish list
// («Закупки»), stock lists and changes, projects.

import { useState } from "react";

import { describeApiError } from "../../api/errors";
import { api } from "../../api/client";
import {
  useAdjustCraftStock,
  useCreateWish,
  useMarkWishBought,
  useShortageToWishlist,
} from "../../features/craft/data";
import { formatQty, unitDisplay } from "../../features/craft/format";
import { linkPriceLabel, priorityChip, WISH_STATUS_LABELS } from "../../features/craft/wishlist";
import { plural } from "../../features/food/units";
import { undoneTitle } from "../../features/food/proposalTitles";
import { useHost } from "../../host/HostContext";
import { Checkbox } from "../../ui/controls";
import { IconBox, IconLayers, IconStore } from "../../ui/icons";
import {
  AssistantCard,
  CardBar,
  CardBody,
  CardPill,
  CardRow,
  CardThumb,
  CheckRow,
  type CardAction,
  type CardBlock,
  type CardState,
  type PillTone,
} from "./AssistantCard";
import { needList, spaceOf, UnreadableResult, useCardEnv, useCardNavigate, type ToolCardProps } from "./env";
import {
  parseBatch,
  parseItems,
  parseProjects,
  parseStockList,
  parseWishes,
  toProject,
  toStock,
  toWish,
  num,
  str,
  type BatchRow,
  type ItemView,
  type MaterialView,
  type ProjectView,
  type WishView,
} from "./shapes";
import { UndoNotes, useCardUndo, useRevertWishes, useWishlistWrite, type AddedWish } from "./undo";

const PURCHASES = "/craft?tab=purchases";
const PROJECTS = "/craft?tab=projects";
const STOCK = "/craft?tab=inventory";

function qtyText(qty: number, unit: string): string {
  return unit ? `${formatQty(qty)} ${unitDisplay(unit)}` : formatQty(qty);
}

function itemMeta(item: Pick<ItemView, "manufacturer" | "article" | "colorName">): string {
  return [[item.manufacturer, item.article].filter(Boolean).join(" "), item.colorName].filter(Boolean).join(" · ");
}

/** «5 позиций» */
function positions(count: number): string {
  return `${count} ${plural(count, ["позиция", "позиции", "позиций"])}`;
}

/** Adds catalogue items to the wish list through the app API; the model is not asked. */
function useAddItems(workspaceId: string) {
  const create = useCreateWish();
  return async (items: Array<{ id: string; name: string }>): Promise<AddedWish[]> => {
    const added: AddedWish[] = [];
    let failure: unknown = null;
    const unique = new Map(items.filter((i) => i.id).map((i) => [i.id, i.name]));
    for (const [id, name] of unique) {
      try {
        const wish = await create.mutateAsync({
          params: { path: { id: workspaceId } },
          body: { catalog_item_id: id, priority: 0 },
        });
        added.push({ id: wish?.id, itemId: id, title: name });
      } catch (cause) {
        failure = cause;
      }
    }
    if (added.length === 0 && failure !== null) {
      throw failure;
    }
    return added;
  };
}

const BATCH_PILL: Record<string, { label: string; tone: PillTone }> = {
  in_stock: { label: "есть", tone: "ok" },
  out_of_stock: { label: "нет", tone: "warn" },
  not_found: { label: "не найдено", tone: "danger" },
  ambiguous: { label: "неоднозначно", tone: "warn" },
  added: { label: "добавлено", tone: "ok" },
  already_wanted: { label: "уже в списке", tone: "muted" },
  error: { label: "ошибка", tone: "danger" },
};

function batchRow(row: BatchRow, index: number): CardBlock {
  const pill = BATCH_PILL[row.status];
  const hasItem = row.name !== "" || row.itemId !== "";
  const hasQty = row.status === "in_stock" || row.status === "out_of_stock";
  return {
    key: `${row.itemId || row.ref}:${index}`,
    row: (
      <CardRow
        lead={<CardThumb imageUrl={row.imageUrl} colorHex={row.colorHex} />}
        title={hasItem ? row.name || row.ref : row.ref}
        subtitle={hasItem ? itemMeta(row) : row.detail}
        qty={hasQty ? qtyText(row.qty, row.unit) : undefined}
        pill={pill ? <CardPill tone={pill.tone}>{pill.label}</CardPill> : undefined}
      />
    ),
  };
}

/** `craft_stock_check`: which of the listed items the warehouse holds. */
export function StockCheck({ args, data }: ToolCardProps) {
  const env = useCardEnv();
  const workspaceId = spaceOf(args, env);
  needList(data, "results");
  const rows = parseBatch(data);
  const addItems = useAddItems(workspaceId);
  const missing = rows.filter((r) => r.status === "out_of_stock" && r.itemId);
  const wishlist = useWishlistWrite(workspaceId, "Недостающие в закупки", () =>
    addItems(missing.map((r) => ({ id: r.itemId, name: r.name || r.ref }))),
  );
  const inStock = rows.filter((r) => r.status === "in_stock").length;
  return (
    <AssistantCard
      state="info"
      icon={IconBox}
      title="Проверка склада"
      subtitle={`${positions(rows.length)} · ${inStock} в наличии`}
      actions={missing.length > 0 ? [wishlist.action] : []}
    >
      {wishlist.status}
      <CardBody blocks={rows.map(batchRow)} />
    </AssistantCard>
  );
}

/** `craft_wishlist_add` and `craft_wishlist_add_many`. */
export function WishAdded({ toolName, args, data }: ToolCardProps) {
  const go = useCardNavigate();
  const env = useCardEnv();
  const revert = useRevertWishes(spaceOf(args, env));
  let blocks: CardBlock[];
  let added: AddedWish[];
  let already = 0;
  if (toolName === "craft_wishlist_add") {
    const wish = toWish(data);
    if (!wish) {
      throw new UnreadableResult();
    }
    added = [{ id: wish.id, title: wish.title }];
    blocks = [wishBlock(wish, <CardPill tone="ok">добавлено</CardPill>)];
  } else {
    needList(data, "results");
    const rows = parseBatch(data);
    added = rows
      .filter((r) => r.status === "added" && r.itemId)
      .map((r) => ({ itemId: r.itemId, title: r.name || r.ref }));
    already = rows.filter((r) => r.status === "already_wanted").length;
    blocks = rows.map(batchRow);
  }
  const undo = useCardUndo(() => revert(added));
  const open: CardAction = { label: "Открыть закупки", variant: "outline", onClick: () => go(PURCHASES) };

  let state: CardState = { state: "done" };
  let title = "Добавлено в закупки";
  let subtitle = positions(added.length);
  let actions = [undo.action, open];
  if (undo.outcome) {
    state = { state: "done", mark: "undone" };
    title = undoneTitle(undo.outcome.restored, undo.outcome.skipped.length);
    actions = [open];
  } else if (added.length === 0) {
    state = already > 0 ? { state: "done" } : { state: "done", mark: "cancelled" };
    title = already > 0 ? "Уже в закупках" : "В закупки ничего не добавлено";
    subtitle = "Ничего не изменилось";
    actions = [open];
  }
  return (
    <AssistantCard {...state} title={title} subtitle={subtitle} actions={actions}>
      <UndoNotes undo={undo} />
      <CardBody blocks={blocks} />
    </AssistantCard>
  );
}

function cheapest(wish: WishView): string {
  const priced = wish.links.filter((l) => l.price !== null);
  if (priced.length === 0) {
    return "";
  }
  const best = priced.reduce((a, b) => ((b.price ?? 0) < (a.price ?? 0) ? b : a));
  return linkPriceLabel({ price: best.price, currency: best.currency });
}

function wishBlock(wish: WishView, pill?: React.ReactNode): CardBlock {
  const unit = wish.item?.unit ?? "";
  return {
    key: wish.id || wish.title,
    row: (
      <CardRow
        lead={<CardThumb imageUrl={wish.item?.imageUrl} colorHex={wish.item?.colorHex} />}
        title={wish.title}
        subtitle={wish.item ? itemMeta(wish.item) : wish.note}
        qty={wish.qtyWanted !== null ? qtyText(wish.qtyWanted, unit) : undefined}
        pill={pill}
      />
    ),
  };
}

function WishRow({ wish, workspaceId }: { wish: WishView; workspaceId: string }) {
  const bought = useMarkWishBought();
  const host = useHost();
  const [done, setDone] = useState(wish.status === "bought");
  const [busy, setBusy] = useState(false);
  const price = cheapest(wish);
  const chip = priorityChip(wish.priority);

  async function toggle(next: boolean) {
    if (!next || done || busy || wish.id === "") {
      return;
    }
    setBusy(true);
    try {
      await bought.mutateAsync({
        params: { path: { id: workspaceId, wish_id: wish.id } },
        body: { add_to_stock: false },
      });
      setDone(true);
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отметить покупку: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  const unit = wish.item?.unit ?? "";
  return (
    <CheckRow
      done={done}
      check={
        <Checkbox
          checked={done}
          disabled={done || busy}
          onCheckedChange={(next) => void toggle(next)}
          aria-label={`Куплено: ${wish.title}`}
        />
      }
      lead={<CardThumb imageUrl={wish.item?.imageUrl} colorHex={wish.item?.colorHex} />}
      title={wish.title}
      subtitle={[wish.item ? itemMeta(wish.item) : wish.note, price].filter(Boolean).join(" · ")}
      qty={wish.qtyWanted !== null ? qtyText(wish.qtyWanted, unit) : undefined}
      pill={chip ? <CardPill tone="warn">{wish.priority >= 2 ? "очень важно" : "важно"}</CardPill> : undefined}
    />
  );
}

const WISH_BANDS: Array<{ status: string; label: string }> = [
  { status: "wanted", label: "Нужно купить" },
  { status: "ordered", label: WISH_STATUS_LABELS.ordered },
  { status: "bought", label: WISH_STATUS_LABELS.bought },
];

/** `craft_wishlist_list`: the shopping list with a tick to mark an item bought. */
export function WishList({ args, data }: ToolCardProps) {
  const go = useCardNavigate();
  const env = useCardEnv();
  const workspaceId = spaceOf(args, env);
  needList(data, "wishes");
  const wishes = parseWishes(data);
  const blocks: CardBlock[] = [];
  for (const band of WISH_BANDS) {
    const group = wishes.filter((w) => w.status === band.status);
    if (group.length === 0) {
      continue;
    }
    blocks.push({ band: band.label });
    for (const wish of group) {
      blocks.push({ key: wish.id || wish.title, row: <WishRow wish={wish} workspaceId={workspaceId} /> });
    }
  }
  return (
    <AssistantCard
      state="info"
      icon={IconStore}
      title="Закупки"
      subtitle={wishes.length === 0 ? "Список пуст" : positions(wishes.length)}
      actions={[{ label: "Открыть", onClick: () => go(PURCHASES) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

function itemRow(item: ItemView, qty: number, index: number): CardBlock {
  const meta = [[item.manufacturer, item.article].filter(Boolean).join(" "), item.category].filter(Boolean).join(" · ");
  return {
    key: `${item.id || item.name}:${index}`,
    row: (
      <CardRow
        lead={<CardThumb imageUrl={item.imageUrl} colorHex={item.colorHex} />}
        title={item.name || meta}
        subtitle={item.name ? [meta, item.colorName].filter(Boolean).join(" · ") : item.colorName}
        qty={qtyText(qty, item.unit)}
      />
    ),
  };
}

/** `craft_inventory_list` and `craft_catalog_search`. */
export function ItemList({ toolName, args, data }: ToolCardProps) {
  const go = useCardNavigate();
  const env = useCardEnv();
  const workspaceId = spaceOf(args, env);
  const addItems = useAddItems(workspaceId);
  const inventory = toolName === "craft_inventory_list";
  needList(data, inventory ? "stock" : "items");
  const rows = inventory
    ? parseStockList(data).map((s) => ({ item: s.item, qty: s.qty }))
    : parseItems(data).map((item) => ({ item, qty: item.stockQty }));
  const lowStock = inventory && num(args.max_qty) !== null;
  const wishlist = useWishlistWrite(workspaceId, "Всё в закупки", () =>
    addItems(rows.map((r) => ({ id: r.item.id, name: r.item.name }))),
  );
  return (
    <AssistantCard
      state="info"
      icon={IconBox}
      title={inventory ? "Склад" : "Найдено"}
      subtitle={rows.length === 0 ? "Ничего нет" : positions(rows.length)}
      actions={
        lowStock && rows.length > 0 ? [wishlist.action] : [{ label: "Открыть", onClick: () => go(STOCK) }]
      }
    >
      {wishlist.status}
      {rows.length > 0 && <CardBody blocks={rows.map((r, i) => itemRow(r.item, r.qty, i))} />}
    </AssistantCard>
  );
}

function round3(value: number): number {
  return Math.round(value * 1000) / 1000;
}

/**
 * Takes a stock change back, but only while the quantity is still the one the
 * change left.
 */
function useRevertAdjust(workspaceId: string) {
  const adjust = useAdjustCraftStock();
  return async (item: ItemView, left: number, delta: number) => {
    const { data, error } = await api.GET("/workspaces/{id}/inventory", {
      params: { path: { id: workspaceId }, query: { q: item.article || item.name, limit: 200 } },
    });
    if (error || !data) {
      throw error ?? new Error("Нет ответа сервера.");
    }
    const now = data.find((entry) => entry.item.id === item.id);
    if (!now || round3(now.qty) !== round3(left)) {
      throw new Error("Остаток уже меняли после этого.");
    }
    await adjust.mutateAsync({
      params: { path: { id: workspaceId, item_id: item.id } },
      body: { delta: -delta, reason: "Отмена из чата" },
    });
    return { restored: 1, skipped: [] };
  };
}

/** `craft_stock_adjust`, `craft_stock_set`, `craft_stock_remove`. */
export function StockChange({ toolName, args, data }: ToolCardProps) {
  const env = useCardEnv();
  const revert = useRevertAdjust(spaceOf(args, env));
  const removed = toolName === "craft_stock_remove";
  const stock = removed ? null : toStock(data);
  if (!removed && !stock) {
    throw new UnreadableResult();
  }
  const delta = toolName === "craft_stock_adjust" ? num(args.delta) : null;
  const undo = useCardUndo(async () => {
    if (!stock || delta === null) {
      return { restored: 0, skipped: [] };
    }
    return revert(stock.item, stock.qty, delta);
  });

  if (!stock) {
    const name = [str(args.manufacturer), str(args.article)].filter(Boolean).join(" ") || "Позиция";
    return (
      <AssistantCard state="done" title="Убрано из запасов">
        <CardRow title={name} pill={<CardPill tone="muted">убрано</CardPill>} />
      </AssistantCard>
    );
  }
  const unit = stock.item.unit;
  const after = qtyText(stock.qty, unit);
  const before = delta !== null ? qtyText(round3(stock.qty - delta), unit) : "";
  const reason = str(args.reason);
  const change =
    delta !== null ? `${delta > 0 ? "+" : "−"}${qtyText(Math.abs(delta), unit)}` : `теперь ${after}`;
  const undone = undo.outcome !== null;
  return (
    <AssistantCard
      {...(undone ? { state: "done" as const, mark: "undone" as const } : { state: "done" as const })}
      title={undone ? "Возвращено, как было" : `Склад обновлён: ${change}`}
      actions={delta !== null && !undone ? [undo.action] : []}
    >
      <UndoNotes undo={undo} />
      <CardRow
        lead={<CardThumb imageUrl={stock.item.imageUrl} colorHex={stock.item.colorHex} />}
        title={stock.item.name || itemMeta(stock.item)}
        subtitle={reason || itemMeta(stock.item)}
        qty={undone ? before : before ? `${before} → ${after}` : after}
      />
    </AssistantCard>
  );
}

function materialRow(material: MaterialView): CardBlock {
  const planned = material.qtyPlanned;
  const share = planned && planned > 0 ? material.qtyUsed / planned : 0;
  return {
    key: material.item.id || material.item.name,
    row: (
      <CardRow
        lead={<CardThumb imageUrl={material.item.imageUrl} colorHex={material.item.colorHex} />}
        title={material.item.name || itemMeta(material.item)}
        subtitle={itemMeta(material.item)}
        qty={planned !== null ? `${formatQty(material.qtyUsed)} / ${formatQty(planned)}` : formatQty(material.qtyUsed)}
        pill={material.shortage > 0 ? <CardPill tone="danger">−{formatQty(material.shortage)}</CardPill> : undefined}
        extra={planned !== null ? <CardBar value={share} /> : undefined}
      />
    ),
  };
}

function ProjectBody({ project, workspaceId }: { project: ProjectView; workspaceId: string }) {
  const go = useCardNavigate();
  const shortage = useShortageToWishlist();
  const short = project.materials.filter((m) => m.shortage > 0).length;
  const count = project.materialCount || project.materials.length;
  const wishlist = useWishlistWrite(workspaceId, "В закупки", async () => {
    const made = await shortage.mutateAsync({ params: { path: { id: workspaceId, project_id: project.id } } });
    return (made ?? []).map((wish) => ({ id: wish.id, title: wish.title }));
  });

  const noun = `${count} ${plural(count, ["материал", "материала", "материалов"])}`;
  return (
    <AssistantCard
      state="info"
      icon={IconLayers}
      title={project.name}
      subtitle={short > 0 ? `${noun} · не хватает ${short}` : noun}
      actions={[
        { label: "Открыть", onClick: () => go(PROJECTS), variant: short > 0 ? "outline" : "primary" },
        ...(short > 0 ? [{ variant: "primary" as const, ...wishlist.action }] : []),
      ]}
    >
      {wishlist.status}
      {project.materials.length > 0 && <CardBody blocks={project.materials.map(materialRow)} />}
    </AssistantCard>
  );
}

/** `craft_project_get`: one project with its materials and shortage. */
export function ProjectCard({ args, data }: ToolCardProps) {
  const env = useCardEnv();
  const project = toProject(data);
  if (!project) {
    throw new UnreadableResult();
  }
  return <ProjectBody project={project} workspaceId={spaceOf(args, env)} />;
}

/** `craft_project_list` and `craft_project_create`. */
export function ProjectList({ toolName, data }: ToolCardProps) {
  const go = useCardNavigate();
  const created = toolName === "craft_project_create";
  if (!created) {
    needList(data, "projects");
  }
  const projects = created ? [toProject(data)].flatMap((p) => p ?? []) : parseProjects(data);
  const blocks: CardBlock[] = projects.map((p) => {
    const count = p.materialCount || p.materials.length;
    const short = p.materials.filter((m) => m.shortage > 0).length;
    return {
      key: p.id || p.name,
      row: (
        <CardRow
          title={p.name}
          subtitle={`${count} ${plural(count, ["материал", "материала", "материалов"])}`}
          pill={
            p.materials.length > 0 ? (
              <CardPill tone={short > 0 ? "danger" : "ok"}>{short > 0 ? `не хватает ${short}` : "всё есть"}</CardPill>
            ) : undefined
          }
        />
      ),
    };
  });
  return (
    <AssistantCard
      {...(created ? { state: "done" as const } : { state: "info" as const, icon: IconLayers })}
      title={created ? "Проект создан" : "Проекты"}
      subtitle={projects.length === 0 ? "Проектов нет" : `${projects.length} ${plural(projects.length, ["проект", "проекта", "проектов"])}`}
      actions={[{ label: "Открыть", onClick: () => go(PROJECTS) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}
