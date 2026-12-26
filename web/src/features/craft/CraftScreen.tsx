import { useEffect, useId, useRef, useState } from "react";

import type { CraftItem, CraftStockEntry } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { setQueryParam, usePageTitle, useQueryParam } from "../../router/router";
import { Button, EmptyState, Notice, Segmented, SelectField, Switch } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconPlus, IconSliders } from "../../ui/icons";
import { FillCube, Kubi } from "../../ui/kubi/Kubi";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { AddStockDialog } from "./AddStockDialog";
import { CraftItemDialog, LinkCraftItemDialog, StockEditDialog } from "./CraftDialogs";
import { useCraftCatalog, useCraftInventory, useCraftReference, useDeleteCraftItem, useProjects } from "./data";
import { ColorTag } from "./ColorTag";
import { LEVEL_FILL, LOW_STOCK_MAX, pickCraftHero, stockLevel } from "./hero";
import { SearchBar, useCraftSearch } from "./SearchBar";
import { Swatch } from "./Swatch";
import { formatQty, unitDisplay, itemColorLabel, itemMeta, qtyLabel } from "./format";
import ProjectsPanel from "./ProjectsPanel";
import PurchasesPanel from "./PurchasesPanel";
import { WarehouseSettings } from "./WarehouseSettings";

import "../../ui/rows.css";
import "./craft.css";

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

/** Shows the filters; while one is applied they stay open. */
function FilterToggle({ open, disabled, onToggle }: { open: boolean; disabled: boolean; onToggle: () => void }) {
  return (
    <button
      type="button"
      className="cv-iconbtn"
      aria-label="Фильтры"
      title="Фильтры"
      aria-expanded={open}
      disabled={disabled}
      onClick={onToggle}
    >
      <IconSliders />
    </button>
  );
}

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

/** The object of a stock row: the maker's photo, else a cube filled by the amount. */
function StockObject({ entry }: { entry: CraftStockEntry }) {
  const level = stockLevel(entry.qty);
  const { item } = entry;
  if (item.image_proxy_url || (!item.color_hex && level === "have")) {
    return <Swatch item={item} zoomable />;
  }
  return <FillCube fill={LEVEL_FILL[level]} color={item.color_hex || "var(--kb-muted)"} />;
}

/** One row of the stock list; pressing it opens everything that changes it. */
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
  const level = stockLevel(entry.qty);
  const detailsId = useId();
  return (
    <li className="kb-row craft-row stock-row">
      <span className="kb-row__lead">
        <StockObject entry={entry} />
      </span>
      <button
        type="button"
        className="kb-row__main stock-row__main"
        aria-label={`Изменить остаток: ${name}`}
        aria-describedby={detailsId}
        onClick={() => onEdit(entry)}
      >
        <span className="stock-row__text" id={detailsId}>
          <span className="kb-row__title">{name}</span>
          <span className="kb-row__sub">
            {[itemMeta(entry.item), entry.item.category_name, entry.location].filter(Boolean).join(" · ")}
          </span>
          {showColor && <ColorTag item={entry.item} />}
          {entry.notes && <span className="kb-row__sub stock-row__notes">{entry.notes}</span>}
        </span>
        <span className={`kb-row__value stock-row__qty stock-row__qty--${level}`}>
          {level === "none" ? (
            <span>нет</span>
          ) : (
            <>
              {level === "low" && <span className="stock-row__low">мало</span>}
              <span>{qtyLabel(entry)}</span>
            </>
          )}
        </span>
      </button>
    </li>
  );
}

/** «Запасы»: what the workspace holds, with filters and quick changes. */
function InventoryPanel({
  workspaceId,
}: {
  workspaceId: string;
}) {
  const host = useHost();
  const search = useCraftSearch();
  const { q, color } = search;
  const [category, setCategory] = useState("");
  const [manufacturer, setManufacturer] = useState("");
  const [lowOnly, setLowOnly] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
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

  const narrowed = category !== "" || manufacturer !== "" || lowOnly;
  const showFilters = filtersOpen || narrowed;

  return (
    <section className="page__section" aria-label="Запасы">
      <div className="craft-filters">
        <SearchBar search={search}>
          <FilterToggle open={showFilters} disabled={narrowed} onToggle={() => setFiltersOpen((value) => !value)} />
        </SearchBar>
        {showFilters && (
          <CraftFilters workspaceId={workspaceId} category={category} manufacturer={manufacturer} onCategory={setCategory} onManufacturer={setManufacturer} />
        )}
      </div>

      {showFilters && (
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
      )}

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
        <ul className="kb-rows" aria-label="Запасы">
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
  const [filtersOpen, setFiltersOpen] = useState(false);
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

  const narrowed = category !== "" || manufacturer !== "" || onlyInStock;
  const showFilters = filtersOpen || narrowed;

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
        <SearchBar search={search}>
          <FilterToggle open={showFilters} disabled={narrowed} onToggle={() => setFiltersOpen((value) => !value)} />
        </SearchBar>
        {showFilters && (
          <CraftFilters workspaceId={workspaceId} category={category} manufacturer={manufacturer} onCategory={setCategory} onManufacturer={setManufacturer} />
        )}
      </div>

      {showFilters && (
        <label className="switch-row">
          <span aria-hidden="true">Только то, что есть в запасах</span>
          <Switch aria-label="Только то, что есть в запасах" checked={onlyInStock} onCheckedChange={setOnlyInStock} />
        </label>
      )}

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

  /** Project opened from the hero; `seq` reopens it from any panel state. */
  const [opened, setOpened] = useState<{ workspaceId: string; id: string | null; seq: number }>({ workspaceId: "", id: null, seq: 0 });
  const sheetRef = useRef<HTMLDivElement>(null);
  const projects = useProjects(current?.id ?? "");
  const hero = pickCraftHero(projects.data ?? []);
  const loaded = current !== null && current !== undefined && projects.isSuccess;

  function openTab(next: Tab) {
    setTab(next);
    setQueryParam("tab", next === "inventory" ? null : next, true);
  }

  function openHeroTarget() {
    openTab("projects");
    const id = hero.target?.kind === "project" ? hero.target.id : null;
    setOpened((last) => ({ workspaceId: current?.id ?? "", id, seq: last.seq + 1 }));
    sheetRef.current?.scrollIntoView?.({ behavior: "smooth", block: "start" });
  }

  return (
    <div className="page page--craft">
      <HeroHeader
        title="Склад"
        shortTitle={loaded ? hero.title : "Склад"}
        heroTitle={loaded ? hero.title : undefined}
        heroText={loaded ? hero.text : undefined}
        right={
          <>
            <SpaceButton app="warehouse" space={space} />
            {current && <WarehouseSettings key={`settings-${current.id}`} workspaceId={current.id} />}
          </>
        }
        visual={<Kubi app="craft" mood={hero.mood} fill={hero.fill} label={hero.kubiLabel} />}
        actions={
          loaded && hero.target ? (
            <HeroButton onClick={openHeroTarget}>{hero.target.kind === "project" ? "Открыть проект" : "К проектам"}</HeroButton>
          ) : undefined
        }
        sheetClassName="craft-sheet"
      >
        <SpaceState app="warehouse" space={space} />

        {current && (
          <div ref={sheetRef} className="craft-sheet__body">
            <Segmented label="Раздел" value={tab} options={TABS} onChange={openTab} />
            {tab === "inventory" && (
              <InventoryPanel key={current.id} workspaceId={current.id} />
            )}
            {tab === "purchases" && <PurchasesPanel workspaceId={current.id} />}
            {tab === "projects" && (
              <ProjectsPanel
                key={`${current.id}:${opened.seq}`}
                workspaceId={current.id}
                initialProjectId={opened.workspaceId === current.id ? opened.id : null}
              />
            )}
            {tab === "catalog" && <CatalogPanel workspaceId={current.id} />}
          </div>
        )}
      </HeroHeader>
    </div>
  );
}
