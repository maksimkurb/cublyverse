import { useEffect, useState } from "react";

import type { CraftItem, CraftStockEntry } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { setQueryParam, usePageTitle, useQueryParam } from "../../router/router";
import { Button, EmptyState, Notice, Segmented, SelectField, Switch } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { IconEdit, IconPlus } from "../../ui/icons";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { AddStockDialog } from "./AddStockDialog";
import { CraftItemDialog, LinkCraftItemDialog, StockEditDialog } from "./CraftDialogs";
import { useCraftCatalog, useCraftInventory, useCraftReference, useDeleteCraftItem } from "./data";
import { ColorTag } from "./ColorTag";
import { SearchBar, useCraftSearch } from "./SearchBar";
import { Swatch } from "./Swatch";
import { formatQty, unitDisplay, itemColorLabel, itemMeta, qtyLabel } from "./format";
import ProjectsPanel from "./ProjectsPanel";
import PurchasesPanel from "./PurchasesPanel";
import { WarehouseSettings } from "./WarehouseSettings";

type Tab = "inventory" | "purchases" | "projects" | "catalog";

function tabOf(value: string | null): Tab | null {
  return value === "inventory" || value === "purchases" || value === "projects" || value === "catalog" ? value : null;
}

const TABS: ReadonlyArray<{ value: Tab; label: string }> = [
  { value: "inventory", label: "Запасы" },
  { value: "purchases", label: "Закупки" },
  { value: "projects", label: "Проекты" },
  { value: "catalog", label: "Каталог" },
];

/** Threshold of the low-stock filter. */
const LOW_STOCK_MAX = 5;

/** Category and manufacturer selects of the stock and catalogue tabs. */
function CraftFilters({
  workspaceId,
  category,
  manufacturer,
  onCategory,
  onManufacturer,
}: {
  workspaceId: string;
  category: string;
  manufacturer: string;
  onCategory: (value: string) => void;
  onManufacturer: (value: string) => void;
}) {
  const reference = useCraftReference(workspaceId);

  return (
    <>
      <SelectField label="Категория" value={category} onChange={(event) => onCategory(event.target.value)}>
        <option value="">Все категории</option>
        {(reference.data?.categories ?? []).map((item) => (
          <option key={item.slug} value={item.slug}>
            {item.name}
          </option>
        ))}
      </SelectField>
      <SelectField label="Производитель" value={manufacturer} onChange={(event) => onManufacturer(event.target.value)}>
        <option value="">Все бренды</option>
        {(reference.data?.manufacturers ?? []).map((item) => (
          <option key={item.id} value={item.name}>
            {item.name}
          </option>
        ))}
      </SelectField>
    </>
  );
}

/** One row of the stock list; the pencil opens everything that changes it. */
function StockRow({
  entry,
  showColor,
  onEdit,
}: {
  entry: CraftStockEntry;
  /** A colour search is on: show what each row was compared by. */
  showColor: boolean;
  onEdit: (entry: CraftStockEntry) => void;
}) {
  const name = entry.item.name;
  const low = entry.qty <= LOW_STOCK_MAX;
  return (
    <li className="card craft-row stock-row">
      <Swatch item={entry.item} zoomable />
      <div className="craft-row__text">
        <span className="craft-row__title">{name}</span>
        <span className="craft-row__meta">
          {[itemMeta(entry.item), entry.item.category_name, entry.location].filter(Boolean).join(" · ")}
        </span>
        {showColor && <ColorTag item={entry.item} />}
        {entry.notes && <span className="craft-row__notes">{entry.notes}</span>}
      </div>
      <span className="craft-row__qty">
        <span className="craft-qty">{qtyLabel(entry)}</span>
        {low && <span className="badge badge--low">мало</span>}
      </span>
      <button type="button" className="cv-iconbtn" aria-label={`Изменить остаток: ${name}`} title="Изменить остаток" onClick={() => onEdit(entry)}>
        <IconEdit />
      </button>
    </li>
  );
}

/** «Запасы»: what the workspace holds, with filters and quick changes. */
function InventoryPanel({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const search = useCraftSearch();
  const { q, color } = search;
  const [category, setCategory] = useState("");
  const [manufacturer, setManufacturer] = useState("");
  const [lowOnly, setLowOnly] = useState(false);
  const [editing, setEditing] = useState<CraftStockEntry | null>(null);
  const [addOpen, setAddOpen] = useState(false);

  useFabAction("Добавить в запасы", () => setAddOpen(true));

  const query = useCraftInventory(workspaceId, {
    q,
    color,
    category,
    manufacturer,
    maxQty: lowOnly ? LOW_STOCK_MAX : undefined,
    limit: 200,
  });
  const rows = query.data ?? [];
  const filtered = q.trim() !== "" || color !== "" || category !== "" || manufacturer !== "" || lowOnly;

  return (
    <section className="page__section" aria-label="Запасы">
      <div className="craft-filters">
        <SearchBar search={search} />
        <CraftFilters workspaceId={workspaceId} category={category} manufacturer={manufacturer} onCategory={setCategory} onManufacturer={setManufacturer} />
      </div>

      <label className="switch-row">
        <span aria-hidden="true">Мало осталось (≤ {LOW_STOCK_MAX})</span>
        <Switch
          aria-label={`Только малое количество, не больше ${LOW_STOCK_MAX}`}
          checked={lowOnly}
          onCheckedChange={(checked) => {
            host.haptic("selection");
            setLowOnly(checked);
          }}
        />
      </label>

      {query.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить запасы: {describeApiError(query.error)}</span>
          <Button size="s" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {query.isSuccess && rows.length === 0 && (
        <EmptyState title={filtered ? "Ничего не найдено" : "Склад пуст"}>
          {filtered
            ? "Измените фильтры или строку поиска."
            : "Нажмите «Добавить»: найдите позицию в каталоге или создайте свою."}
        </EmptyState>
      )}

      {rows.length > 0 && (
        <ul className="card-list" aria-label="Запасы">
          {rows.map((entry) => (
            <StockRow
              key={entry.item.id}
              entry={entry}
              showColor={color !== ""}
              onEdit={setEditing}
            />
          ))}
        </ul>
      )}

      {addOpen && <AddStockDialog workspaceId={workspaceId} onClose={() => setAddOpen(false)} />}
      {editing && <StockEditDialog workspaceId={workspaceId} entry={editing} onClose={() => setEditing(null)} />}
    </section>
  );
}

/** One catalogue result with its stock and actions. */
function CatalogRow({
  item,
  showColor,
  onAdd,
  onLink,
  onEdit,
  onDelete,
}: {
  item: CraftItem;
  showColor: boolean;
  onEdit: (item: CraftItem) => void;
  onDelete: (item: CraftItem) => void;
  onAdd: (item: CraftItem) => void;
  onLink: (item: CraftItem) => void;
}) {
  const stock = item.stock_qty > 0 ? `есть ${formatQty(item.stock_qty)} ${unitDisplay(item.unit)}` : "";
  return (
    <li className="card craft-row catalog-row">
      <Swatch item={item} zoomable />
      <div className="craft-row__text">
        <span className="craft-row__title">
          {item.name}
          {item.private && <span className="badge craft-row__badge">Частная</span>}
        </span>
        <span className="craft-row__meta">
          {[itemColorLabel(item), itemMeta(item), item.category_name].filter(Boolean).join(" · ")}
        </span>
        {showColor && <ColorTag item={item} />}
        {stock && <span className="craft-qty">{stock}</span>}
      </div>
      <button
        type="button"
        className="cv-iconbtn"
        aria-label={`Добавить на склад: ${item.name}`}
        title="Добавить на склад"
        onClick={() => onAdd(item)}
      >
        <IconPlus />
      </button>
      {item.private && (
        <div className="craft-row__side">
          <Button size="s" aria-label={`Изменить позицию: ${item.name}`} onClick={() => onEdit(item)}>
            Изменить
          </Button>
          <Button size="s" aria-label={`Связать с каталогом: ${item.name}`} onClick={() => onLink(item)}>
            Связать
          </Button>
          <Button size="s" variant="danger" aria-label={`Удалить позицию: ${item.name}`} onClick={() => onDelete(item)}>
            Удалить
          </Button>
        </div>
      )}
    </li>
  );
}

/** «Каталог»: search the shared catalogue, create private items and stock them. */
function CatalogPanel({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const remove = useDeleteCraftItem();
  const [editing, setEditing] = useState<CraftItem | null>(null);
  const search = useCraftSearch();
  const { q, color } = search;
  const [category, setCategory] = useState("");
  const [manufacturer, setManufacturer] = useState("");
  const [onlyInStock, setOnlyInStock] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [linking, setLinking] = useState<CraftItem | null>(null);
  const [adding, setAdding] = useState<CraftItem | null>(null);

  useFabAction("Новая позиция", () => setCreateOpen(true));

  const query = useCraftCatalog(workspaceId, {
    q,
    color,
    category,
    manufacturer,
    onlyInStock,
    limit: 100,
  });
  const items = query.data ?? [];
  const filtered = q.trim() !== "" || color !== "" || category !== "" || manufacturer !== "" || onlyInStock;

  async function handleDelete(item: CraftItem) {
    if (!(await host.showConfirm(`Удалить «${item.name}» вместе с остатком, закупками и планами проектов?`))) {
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, item_id: item.id } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить позицию: ${describeApiError(cause)}`);
    }
  }

  return (
    <section className="page__section" aria-label="Каталог">
      <div className="craft-filters">
        <SearchBar search={search} />
        <CraftFilters workspaceId={workspaceId} category={category} manufacturer={manufacturer} onCategory={setCategory} onManufacturer={setManufacturer} />
      </div>

      <label className="switch-row">
        <span aria-hidden="true">Только то, что есть в запасах</span>
        <Switch aria-label="Только то, что есть в запасах" checked={onlyInStock} onCheckedChange={setOnlyInStock} />
      </label>

      {query.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {query.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить каталог: {describeApiError(query.error)}</span>
          <Button size="s" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {query.isSuccess && items.length === 0 && (
        <EmptyState title={filtered ? "Ничего не найдено" : "Каталог пуст"}>
          {filtered ? "Измените фильтры или строку поиска." : "Создайте частную позицию: она видна только участникам этого пространства."}
        </EmptyState>
      )}

      {items.length > 0 && (
        <ul className="card-list" aria-label="Каталог">
          {items.map((item) => (
            <CatalogRow
              key={item.id}
              item={item}
              showColor={color !== ""}
              onAdd={setAdding}
              onLink={setLinking}
              onEdit={setEditing}
              onDelete={(value) => void handleDelete(value)}
            />
          ))}
        </ul>
      )}

      {createOpen && (
        <CraftItemDialog workspaceId={workspaceId} onClose={() => setCreateOpen(false)} onSaved={() => setCreateOpen(false)} />
      )}
      {editing && (
        <CraftItemDialog workspaceId={workspaceId} item={editing} onClose={() => setEditing(null)} onSaved={() => setEditing(null)} />
      )}
      {adding && <AddStockDialog workspaceId={workspaceId} item={adding} onClose={() => setAdding(null)} />}
      {linking && <LinkCraftItemDialog workspaceId={workspaceId} item={linking} onClose={() => setLinking(null)} />}
    </section>
  );
}

/**
 * «Склад»: stock, purchases, projects and catalogue of the selected warehouse
 * space.
 */
export default function CraftScreen() {
  const hinted = useQueryParam("tab");
  const [tab, setTab] = useState<Tab>(() => tabOf(hinted) ?? "inventory");
  usePageTitle("Склад");

  // The assistant cards open a tab through `/craft?tab=…`.
  useEffect(() => {
    const next = tabOf(hinted);
    if (next) {
      setTab(next);
    }
  }, [hinted]);

  const space = useCurrentWorkspace("warehouse");
  const current = space.current;
  const voiceAvailable = useAnyVoiceAvailable();
  useRegisterVoiceFab(
    current ? { workspaceId: current.id, screen: "craft", week: "", available: voiceAvailable } : null,
  );

  return (
    <div className="page">
      <header className="page__head page__head--app page__head--bar">
        <div className="page__head-title">
          <span className="page__head-mark" aria-hidden="true" />
          <h1 className="page__title">Склад</h1>
        </div>
        <SpaceButton app="warehouse" space={space} />
        {current && <WarehouseSettings key={`settings-${current.id}`} workspaceId={current.id} />}
      </header>

      <SpaceState app="warehouse" space={space} />

      {current && (
        <>
          <Segmented label="Раздел" value={tab} options={TABS} onChange={(next) => { setTab(next); setQueryParam("tab", next === "inventory" ? null : next, true); }} />
          {tab === "inventory" && <InventoryPanel key={current.id} workspaceId={current.id} />}
          {tab === "purchases" && <PurchasesPanel workspaceId={current.id} />}
          {tab === "projects" && <ProjectsPanel key={current.id} workspaceId={current.id} />}
          {tab === "catalog" && <CatalogPanel workspaceId={current.id} />}
        </>
      )}
    </div>
  );
}
