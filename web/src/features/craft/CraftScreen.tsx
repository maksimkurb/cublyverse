import { useEffect, useRef, useState } from "react";

import type { CraftItem, CraftStockEntry } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { AddButton, Badge, Chips, EmptyState, Menu, Skeleton } from "../../ui/controls";
import { useRegisterVoiceFab } from "../../ui/fabs";
import { HeroButton, HeroHeader } from "../../ui/HeroHeader";
import { IconBack, IconSliders } from "../../ui/icons";
import { FillRing, Kubi } from "../../ui/kubi/Kubi";
import { useMedia, WIDE_QUERY } from "../../ui/media";
import { openSectionTab, SectionTabs, useSectionTab } from "../../ui/SectionTabs";
import { useAnyVoiceAvailable } from "../food/livekit";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { AddStockDialog } from "./AddStockDialog";
import { ColorTag } from "./ColorTag";
import { CraftItemDialog, LinkCraftItemDialog, StockEditDialog } from "./CraftDialogs";
import { useCraftCatalog, useCraftInventory, useCraftReference, useDeleteCraftItem, useProjects } from "./data";
import { formatQty, itemColorLabel, itemMeta, qtyLabel, unitDisplay } from "./format";
import { LEVEL_FILL, LOW_STOCK_MAX, pickCraftHero, stockLevel } from "./hero";
import { LoadError } from "./LoadError";
import { projectSummary } from "./project";
import { ProjectMenu } from "./ProjectMenu";
import ProjectsPanel from "./ProjectsPanel";
import PurchasesPanel from "./PurchasesPanel";
import { ItemRow } from "./rows";
import { SearchBar, useCraftSearch } from "./SearchBar";
import { Swatch } from "./Swatch";
import { CRAFT_TABS, type CraftTab } from "./tabs";
import { WarehouseSettings } from "./WarehouseSettings";

import "../../ui/rows.css";
import "./craft.css";


const FLAG = "flag";
const CATEGORY = "c:";

/**
 * The filters under the search field: one yes / no chip and the categories,
 * one of which can be chosen. Brands stand in a second row.
 */
function CraftFilters({
  workspaceId,
  flag,
  category,
  onCategory,
  manufacturer,
  onManufacturer,
  brandsOpen,
}: {
  workspaceId: string;
  flag: { label: string; ariaLabel?: string; on: boolean; onChange: (on: boolean) => void };
  category: string;
  onCategory: (value: string) => void;
  manufacturer: string;
  onManufacturer: (value: string) => void;
  brandsOpen: boolean;
}) {
  const host = useHost();
  const reference = useCraftReference(workspaceId);
  // A mouse cannot drag a row of chips sideways.
  const wide = useMedia(WIDE_QUERY);
  const chosen = category ? [CATEGORY + category] : [];

  return (
    <>
      <Chips
        label="Фильтры"
        multiple
        wrap={wide}
        value={flag.on ? [FLAG, ...chosen] : chosen}
        options={[
          { value: FLAG, label: flag.label, ariaLabel: flag.ariaLabel },
          ...(reference.data?.categories ?? []).map((item) => ({ value: CATEGORY + item.slug, label: item.name })),
        ]}
        onChange={(next) => {
          host.haptic("selection");
          flag.onChange(next.includes(FLAG));
          const categories = next.filter((value) => value.startsWith(CATEGORY));
          // A newly pressed category replaces the chosen one.
          const added = categories.find((value) => value !== CATEGORY + category);
          onCategory(added ? added.slice(CATEGORY.length) : categories.length > 0 ? category : "");
        }}
      />
      {brandsOpen && (
        <Chips
          label="Бренд"
          wrap={wide}
          value={manufacturer || null}
          options={(reference.data?.manufacturers ?? []).map((item) => ({ value: item.name, label: item.name }))}
          onChange={(next) => {
            host.haptic("selection");
            onManufacturer(next === manufacturer ? "" : next);
          }}
        />
      )}
    </>
  );
}

/** Shows the brand chips; while a brand is chosen they stay. */
function BrandToggle({ workspaceId, open, locked, onToggle }: { workspaceId: string; open: boolean; locked: boolean; onToggle: () => void }) {
  const reference = useCraftReference(workspaceId);
  if ((reference.data?.manufacturers ?? []).length === 0) {
    return null;
  }
  return (
    <button
      type="button"
      className="cv-iconbtn"
      aria-label="Фильтр по бренду"
      title="Фильтр по бренду"
      aria-expanded={open}
      disabled={locked}
      onClick={onToggle}
    >
      <IconSliders />
    </button>
  );
}

/** The object of a stock row: the maker's photo, else a ring filled by the amount. */
function StockObject({ entry }: { entry: CraftStockEntry }) {
  const { item } = entry;
  if (item.image_proxy_url) {
    return <Swatch item={item} zoomable />;
  }
  return <FillRing fill={LEVEL_FILL[stockLevel(entry.qty)]} color={item.color_hex || "var(--kb-muted)"} dot={Boolean(item.color_hex)} />;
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
  const { item } = entry;
  const level = stockLevel(entry.qty);
  const about = [itemMeta(item) || item.category_name, entry.location].filter(Boolean).join(" · ");
  const color = showColor && item.color_hex;
  return (
    <ItemRow
      item={item}
      lead={<StockObject entry={entry} />}
      sub={
        (color || about) && (
          <>
            {color && <ColorTag item={item} />}
            {color && about && " · "}
            {about}
          </>
        )
      }
      action={{ label: `Изменить остаток: ${item.name}`, onClick: () => onEdit(entry) }}
      tail={
        level === "none" ? (
          <span className="craft-none">нет</span>
        ) : (
          <>
            {level === "low" && <Badge tone="warn">мало</Badge>}
            <span>{qtyLabel(entry)}</span>
          </>
        )
      }
    />
  );
}

/** «Запасы»: what the workspace holds, with filters and quick changes. */
function InventoryPanel({ workspaceId }: { workspaceId: string }) {
  const search = useCraftSearch();
  const { q, color } = search;
  const [category, setCategory] = useState("");
  const [manufacturer, setManufacturer] = useState("");
  const [lowOnly, setLowOnly] = useState(false);
  const [brandsOpen, setBrandsOpen] = useState(false);
  const [editing, setEditing] = useState<CraftStockEntry | null>(null);
  const [addOpen, setAddOpen] = useState(false);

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
  const showBrands = brandsOpen || manufacturer !== "";

  return (
    <>
      <div className="kb-stack">
        <AddButton onClick={() => setAddOpen(true)}>Добавить в запасы</AddButton>
      </div>
      <SearchBar search={search}>
        <BrandToggle workspaceId={workspaceId} open={showBrands} locked={manufacturer !== ""} onToggle={() => setBrandsOpen((value) => !value)} />
      </SearchBar>
      <CraftFilters
        workspaceId={workspaceId}
        flag={{ label: "Мало", ariaLabel: `Мало: не больше ${LOW_STOCK_MAX}`, on: lowOnly, onChange: setLowOnly }}
        category={category}
        onCategory={setCategory}
        manufacturer={manufacturer}
        onManufacturer={setManufacturer}
        brandsOpen={showBrands}
      />

      {query.isPending && <Skeleton rows={4} />}
      {query.isError && (
        <div className="kb-stack">
          <LoadError what="запасы" error={query.error} onRetry={() => void query.refetch()} />
        </div>
      )}
      {query.isSuccess && rows.length === 0 && (
        <EmptyState title={filtered ? "Ничего не найдено" : "Склад пуст"}>
          {filtered
            ? "Измените фильтры или строку поиска."
            : "Нажмите «Добавить в запасы»: найдите позицию в каталоге или создайте свою."}
        </EmptyState>
      )}

      {rows.length > 0 && (
        <ul className="kb-rows kb-rows--picture" aria-label="Запасы">
          {rows.map((entry) => (
            <StockRow key={entry.item.id} entry={entry} showColor={color !== ""} onEdit={setEditing} />
          ))}
        </ul>
      )}

      {addOpen && <AddStockDialog workspaceId={workspaceId} onClose={() => setAddOpen(false)} />}
      {editing && <StockEditDialog workspaceId={workspaceId} entry={editing} onClose={() => setEditing(null)} />}
    </>
  );
}

/** One catalogue result: pressing it adds to the stock. */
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
  const about = [item.private ? "своя позиция" : "", itemColorLabel(item), itemMeta(item) || item.category_name].filter(Boolean).join(" · ");
  const color = showColor && item.color_hex;
  return (
    <ItemRow
      item={item}
      zoomable
      sub={
        (color || about) && (
          <>
            {color && <ColorTag item={item} />}
            {color && about && " · "}
            {about}
          </>
        )
      }
      action={{ label: `Добавить на склад: ${item.name}`, onClick: () => onAdd(item) }}
      tail={
        (stock || item.private) && (
          <>
            {stock && <span>{stock}</span>}
            {item.private && (
              <Menu
                label={`Действия: ${item.name}`}
                items={[
                  { label: "Изменить", onSelect: () => onEdit(item) },
                  { label: "Связать с каталогом", onSelect: () => onLink(item) },
                  { label: "Удалить", danger: true, onSelect: () => onDelete(item) },
                ]}
              />
            )}
          </>
        )
      }
    />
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
  const [brandsOpen, setBrandsOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [linking, setLinking] = useState<CraftItem | null>(null);
  const [adding, setAdding] = useState<CraftItem | null>(null);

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
  const showBrands = brandsOpen || manufacturer !== "";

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
    <>
      <div className="kb-stack">
        <AddButton onClick={() => setCreateOpen(true)}>Новая позиция</AddButton>
      </div>
      <SearchBar search={search}>
        <BrandToggle workspaceId={workspaceId} open={showBrands} locked={manufacturer !== ""} onToggle={() => setBrandsOpen((value) => !value)} />
      </SearchBar>
      <CraftFilters
        workspaceId={workspaceId}
        flag={{ label: "В запасах", ariaLabel: "В запасах: только то, что есть", on: onlyInStock, onChange: setOnlyInStock }}
        category={category}
        onCategory={setCategory}
        manufacturer={manufacturer}
        onManufacturer={setManufacturer}
        brandsOpen={showBrands}
      />

      {query.isPending && <Skeleton rows={4} />}
      {query.isError && (
        <div className="kb-stack">
          <LoadError what="каталог" error={query.error} onRetry={() => void query.refetch()} />
        </div>
      )}
      {query.isSuccess && items.length === 0 && (
        <EmptyState title={filtered ? "Ничего не найдено" : "Каталог пуст"}>
          {filtered ? "Измените фильтры или строку поиска." : "Нажмите «Новая позиция»: она видна только участникам этого пространства."}
        </EmptyState>
      )}

      {items.length > 0 && (
        <ul className="kb-rows kb-rows--picture" aria-label="Каталог">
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
    </>
  );
}

/**
 * «Склад»: stock, purchases, projects and catalogue of the selected warehouse
 * space.
 */
export default function CraftScreen() {
  // The assistant cards open a tab through `/craft?tab=…`.
  const tab = useSectionTab(CRAFT_TABS);
  usePageTitle("Склад");
  const host = useHost();

  const space = useCurrentWorkspace("warehouse");
  const current = space.current;
  const voiceAvailable = useAnyVoiceAvailable();
  useRegisterVoiceFab(
    current ? { workspaceId: current.id, screen: "craft", week: "", available: voiceAvailable } : null,
  );

  /** The project whose page is open; kept per space. */
  const [opened, setOpened] = useState<{ workspaceId: string; id: string | null }>({ workspaceId: "", id: null });
  const anchorRef = useRef<HTMLDivElement>(null);
  const projects = useProjects(current?.id ?? "");
  const hero = pickCraftHero(projects.data ?? []);
  const loaded = current !== null && current !== undefined && projects.isSuccess;

  const projectId = tab === "projects" && current && opened.workspaceId === current.id ? opened.id : null;
  const project = projects.data?.find((entry) => entry.id === projectId);
  const projectHero = project ? pickCraftHero([project]) : null;

  function selectProject(id: string | null) {
    setOpened({ workspaceId: current?.id ?? "", id });
  }

  // The side menu changes the tab past `openTab`: leaving closes the project.
  useEffect(() => {
    if (tab !== "projects") {
      setOpened((last) => (last.id === null ? last : { ...last, id: null }));
    }
  }, [tab]);

  function openTab(next: CraftTab) {
    selectProject(null);
    openSectionTab(CRAFT_TABS, next);
  }

  function openHeroTarget() {
    openTab("projects");
    selectProject(hero.target?.kind === "project" ? hero.target.id : null);
    anchorRef.current?.scrollIntoView?.({ behavior: "smooth", block: "start" });
  }

  const above = <SectionTabs tabs={CRAFT_TABS} value={tab} onChange={openTab} />;

  return (
    <div className="page page--craft">
      <HeroHeader
        above={above}
        title={projectId ? "Проект" : "Склад"}
        shortTitle={projectId ? (project?.name ?? "Проект") : loaded ? hero.title : "Склад"}
        heroTitle={projectId ? project?.name : loaded ? hero.title : undefined}
        heroText={projectId ? project && projectSummary(project) : loaded ? hero.text : undefined}
        back={
          projectId && !host.isTelegram ? (
            <button type="button" className="cv-iconbtn kb-back" aria-label="К списку проектов" onClick={() => selectProject(null)}>
              <IconBack />
            </button>
          ) : undefined
        }
        right={
          projectId ? (
            project &&
            current && <ProjectMenu key={project.id} workspaceId={current.id} project={project} onDeleted={() => selectProject(null)} />
          ) : (
            <>
              <SpaceButton app="warehouse" space={space} />
              {current && <WarehouseSettings key={`settings-${current.id}`} workspaceId={current.id} />}
            </>
          )
        }
        visual={
          projectHero ? (
            <Kubi app="craft" mood={projectHero.mood} fill={projectHero.fill} label={projectHero.kubiLabel} />
          ) : (
            <Kubi app="craft" mood={hero.mood} fill={hero.fill} label={hero.kubiLabel} />
          )
        }
        actions={
          !projectId && loaded && hero.target ? (
            <HeroButton onClick={openHeroTarget}>{hero.target.kind === "project" ? "Открыть проект" : "К проектам"}</HeroButton>
          ) : undefined
        }
        sheetClassName="craft-sheet"
      >
        <SpaceState app="warehouse" space={space} />
        <div ref={anchorRef} className="craft-anchor" />

        {current && (
          <>
            {tab === "inventory" && <InventoryPanel key={current.id} workspaceId={current.id} />}
            {tab === "purchases" && <PurchasesPanel workspaceId={current.id} />}
            {tab === "projects" && (
              <ProjectsPanel key={current.id} workspaceId={current.id} selectedId={projectId} onSelect={selectProject} />
            )}
            {tab === "catalog" && <CatalogPanel workspaceId={current.id} />}
          </>
        )}
      </HeroHeader>
    </div>
  );
}
