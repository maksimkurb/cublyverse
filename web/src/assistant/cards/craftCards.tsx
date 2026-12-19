// Ready cards of the craft warehouse tools: stock checks, the wish list
// («Закупки»), stock lists and changes, projects.

import { useState } from "react";

import { describeApiError } from "../../api/errors";
import {
  useCreateWish,
  useMarkWishBought,
  useShortageToWishlist,
} from "../../features/craft/data";
import { formatQty, unitDisplay } from "../../features/craft/format";
import { linkPriceLabel, priorityChip, WISH_STATUS_LABELS } from "../../features/craft/wishlist";
import { plural } from "../../features/food/units";
import { useHost } from "../../host/HostContext";
import { Checkbox } from "../../ui/controls";
import { IconBox, IconLayers, IconStore, IconSwap } from "../../ui/icons";
import {
  AssistantCard,
  CardBar,
  CardBody,
  CardPill,
  CardRow,
  CardThumb,
  CheckRow,
  type CardBlock,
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
function useAddToWishlist(workspaceId: string) {
  const create = useCreateWish();
  const host = useHost();
  const [state, setState] = useState<"idle" | "busy" | "done">("idle");
  const [added, setAdded] = useState(0);

  async function run(itemIds: string[]) {
    const ids = [...new Set(itemIds.filter(Boolean))];
    setState("busy");
    const results: Array<"ok" | Error> = [];
    for (const id of ids) {
      try {
        await create.mutateAsync({ params: { path: { id: workspaceId } }, body: { catalog_item_id: id, priority: 0 } });
        results.push("ok");
      } catch (cause) {
        results.push(cause instanceof Error ? cause : new Error(describeApiError(cause)));
      }
    }
    const ok = results.filter((r) => r === "ok").length;
    if (ok === 0 && ids.length > 0) {
      setState("idle");
      host.haptic("error");
      const first = results.find((r): r is Error => r instanceof Error);
      await host.showAlert(`Не удалось добавить в закупки: ${first ? describeApiError(first) : ""}`);
      return;
    }
    setAdded(ok);
    setState("done");
    host.haptic("success");
  }

  return { state, added, run };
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
  const wishlist = useAddToWishlist(workspaceId);
  const missing = rows.filter((r) => r.status === "out_of_stock" && r.itemId);
  const inStock = rows.filter((r) => r.status === "in_stock").length;
  return (
    <AssistantCard
      icon={IconBox}
      title="Проверка склада"
      subtitle={`${positions(rows.length)} · ${inStock} в наличии`}
      actions={
        missing.length > 0
          ? [
              {
                label: wishlist.state === "done" ? "Добавлено" : "Недостающие в закупки",
                onClick: () => void wishlist.run(missing.map((r) => r.itemId)),
                loading: wishlist.state === "busy",
                disabled: wishlist.state === "done",
              },
            ]
          : []
      }
    >
      <CardBody blocks={rows.map(batchRow)} />
    </AssistantCard>
  );
}

/** `craft_wishlist_add` and `craft_wishlist_add_many`. */
export function WishAdded({ toolName, data }: ToolCardProps) {
  const go = useCardNavigate();
  let blocks: CardBlock[];
  let count: number;
  if (toolName === "craft_wishlist_add") {
    const wish = toWish(data);
    const rows = wish ? [wish] : [];
    count = rows.length;
    blocks = rows.map((w) => wishBlock(w, <CardPill tone="ok">добавлено</CardPill>));
  } else {
    needList(data, "results");
    const rows = parseBatch(data);
    count = rows.filter((r) => r.status === "added" || r.status === "already_wanted").length;
    blocks = rows.map(batchRow);
  }
  return (
    <AssistantCard
      icon={IconStore}
      title="Добавлено в закупки"
      subtitle={positions(count)}
      actions={[{ label: "Открыть закупки", onClick: () => go(PURCHASES) }]}
    >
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
  const wishlist = useAddToWishlist(workspaceId);
  const inventory = toolName === "craft_inventory_list";
  needList(data, inventory ? "stock" : "items");
  const rows = inventory
    ? parseStockList(data).map((s) => ({ item: s.item, qty: s.qty }))
    : parseItems(data).map((item) => ({ item, qty: item.stockQty }));
  const lowStock = inventory && num(args.max_qty) !== null;
  return (
    <AssistantCard
      icon={IconBox}
      title={inventory ? "Склад" : "Найдено"}
      subtitle={rows.length === 0 ? "Ничего нет" : positions(rows.length)}
      actions={
        lowStock && rows.length > 0
          ? [
              {
                label: wishlist.state === "done" ? "Добавлено" : "Всё в закупки",
                onClick: () => void wishlist.run(rows.map((r) => r.item.id)),
                loading: wishlist.state === "busy",
                disabled: wishlist.state === "done",
              },
            ]
          : [{ label: "Открыть", onClick: () => go(STOCK) }]
      }
    >
      {rows.length > 0 && <CardBody blocks={rows.map((r, i) => itemRow(r.item, r.qty, i))} />}
    </AssistantCard>
  );
}

/** `craft_stock_adjust`, `craft_stock_set`, `craft_stock_remove`. */
export function StockChange({ toolName, args, data }: ToolCardProps) {
  if (toolName === "craft_stock_remove") {
    const name = [str(args.manufacturer), str(args.article)].filter(Boolean).join(" ") || "Позиция";
    return (
      <AssistantCard icon={IconSwap} title="Склад обновлён">
        <CardRow title={name} subtitle="Убрано из запасов" pill={<CardPill tone="muted">убрано</CardPill>} />
      </AssistantCard>
    );
  }
  const stock = toStock(data);
  if (!stock) {
    throw new UnreadableResult();
  }
  const delta = toolName === "craft_stock_adjust" ? num(args.delta) : null;
  const unit = stock.item.unit;
  const after = qtyText(stock.qty, unit);
  const before = delta !== null ? qtyText(Math.round((stock.qty - delta) * 1000) / 1000, unit) : "";
  const reason = str(args.reason);
  return (
    <AssistantCard
      icon={IconSwap}
      title="Склад обновлён"
      subtitle={delta !== null ? `${delta > 0 ? "+" : "−"}${qtyText(Math.abs(delta), unit)}` : undefined}
    >
      <CardRow
        lead={<CardThumb imageUrl={stock.item.imageUrl} colorHex={stock.item.colorHex} />}
        title={stock.item.name || itemMeta(stock.item)}
        subtitle={reason || itemMeta(stock.item)}
        qty={before ? `${before} → ${after}` : after}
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
  const host = useHost();
  const [state, setState] = useState<"idle" | "busy" | "done">("idle");
  const short = project.materials.filter((m) => m.shortage > 0).length;
  const count = project.materialCount || project.materials.length;

  async function toWishlist() {
    setState("busy");
    try {
      await shortage.mutateAsync({ params: { path: { id: workspaceId, project_id: project.id } } });
      setState("done");
      host.haptic("success");
    } catch (cause) {
      setState("idle");
      host.haptic("error");
      await host.showAlert(`Не удалось добавить в закупки: ${describeApiError(cause)}`);
    }
  }

  const noun = `${count} ${plural(count, ["материал", "материала", "материалов"])}`;
  return (
    <AssistantCard
      icon={IconLayers}
      title={project.name}
      subtitle={short > 0 ? `${noun} · не хватает ${short}` : noun}
      actions={[
        { label: "Открыть", onClick: () => go(PROJECTS), variant: short > 0 ? "outline" : "primary" },
        ...(short > 0
          ? [
              {
                label: state === "done" ? "Добавлено" : "В закупки",
                onClick: () => void toWishlist(),
                loading: state === "busy",
                disabled: state === "done",
                variant: "primary" as const,
              },
            ]
          : []),
      ]}
    >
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
      icon={IconLayers}
      title={created ? "Проект создан" : "Проекты"}
      subtitle={projects.length === 0 ? "Проектов нет" : `${projects.length} ${plural(projects.length, ["проект", "проекта", "проектов"])}`}
      actions={[{ label: "Открыть", onClick: () => go(PROJECTS) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}
