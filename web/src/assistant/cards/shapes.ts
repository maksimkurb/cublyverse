// Shapes of the tool results the chat draws as ready cards, and the defensive
// parsers that turn them into small view models. The JSON comes from the
// server tools: craft and reminders return the MCP output structs
// (internal/features/craft/mcp*.go, internal/features/reminders/mcp.go), food
// returns the compact voice-tool rows (internal/features/food/voice_tools.go).
// Unknown fields are ignored and missing ones tolerated; a result that cannot
// be read at all parses to `null` and the chat keeps its text step.

export type Rec = Record<string, unknown>;

export function isRec(value: unknown): value is Rec {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function str(value: unknown): string {
  return typeof value === "string" ? value : "";
}

export function num(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

export function recs(value: unknown): Rec[] {
  return Array.isArray(value) ? value.filter(isRec) : [];
}

export function strs(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
}

/**
 * The result of a tool call as an object. The AG-UI client hands over parsed
 * JSON when the content is valid JSON and the raw string otherwise (a result
 * cut at the size limit ends up as the latter). A tool error comes as
 * `{"error": "..."}` with `isError` left false, so it is detected here.
 */
export function toolResult(raw: unknown): Rec | null {
  let value = raw;
  if (typeof value === "string") {
    try {
      value = JSON.parse(value);
    } catch {
      return null;
    }
  }
  if (!isRec(value)) {
    return null;
  }
  if (typeof value.error === "string" && value.error !== "") {
    return null;
  }
  return value;
}

/** A catalogue item (craft `mcpItem`). */
export interface ItemView {
  id: string;
  name: string;
  manufacturer: string;
  article: string;
  category: string;
  colorName: string;
  colorHex: string;
  imageUrl: string;
  unit: string;
  stockQty: number;
}

export function toItem(raw: unknown): ItemView | null {
  if (!isRec(raw)) {
    return null;
  }
  return {
    id: str(raw.id),
    name: str(raw.name),
    manufacturer: str(raw.manufacturer),
    article: str(raw.article),
    category: str(raw.category_name) || str(raw.category),
    colorName: str(raw.color_name),
    colorHex: str(raw.color_hex),
    imageUrl: str(raw.image_url),
    unit: str(raw.unit),
    stockQty: num(raw.stock_qty) ?? 0,
  };
}

/** One entry of `craft_stock_check` / `craft_wishlist_add_many` (`mcpBatchResult`). */
export interface BatchRow {
  ref: string;
  status: string;
  itemId: string;
  name: string;
  manufacturer: string;
  article: string;
  qty: number;
  unit: string;
  colorName: string;
  colorHex: string;
  imageUrl: string;
  detail: string;
}

export function parseBatch(result: Rec): BatchRow[] {
  return recs(result.results).map((r) => ({
    ref: str(r.ref),
    status: str(r.status),
    itemId: str(r.item_id),
    name: str(r.name),
    manufacturer: str(r.manufacturer),
    article: str(r.article),
    qty: num(r.qty) ?? 0,
    unit: str(r.unit),
    colorName: str(r.color_name),
    colorHex: str(r.color_hex),
    imageUrl: str(r.image_url),
    detail: str(r.detail),
  }));
}

export interface WishLinkView {
  url: string;
  shopName: string;
  price: number | null;
  currency: string;
}

/** A wish list entry (craft `mcpWish`). */
export interface WishView {
  id: string;
  title: string;
  qtyWanted: number | null;
  priority: number;
  status: string;
  note: string;
  item: ItemView | null;
  links: WishLinkView[];
}

export function toWish(raw: unknown): WishView | null {
  if (!isRec(raw) || str(raw.title) === "") {
    return null;
  }
  return {
    id: str(raw.id),
    title: str(raw.title),
    qtyWanted: num(raw.qty_wanted),
    priority: num(raw.priority) ?? 0,
    status: str(raw.status) || "wanted",
    note: str(raw.note),
    item: toItem(raw.item),
    links: recs(raw.links).map((l) => ({
      url: str(l.url),
      shopName: str(l.shop_name),
      price: num(l.price),
      currency: str(l.currency),
    })),
  };
}

export function parseWishes(result: Rec): WishView[] {
  return recs(result.wishes).flatMap((w) => toWish(w) ?? []);
}

/** A stock row (craft `mcpStock`). */
export interface StockView {
  item: ItemView;
  qty: number;
  location: string;
}

export function toStock(raw: unknown): StockView | null {
  if (!isRec(raw)) {
    return null;
  }
  const item = toItem(raw.item);
  if (!item) {
    return null;
  }
  return { item, qty: num(raw.qty) ?? item.stockQty, location: str(raw.location) };
}

export function parseStockList(result: Rec): StockView[] {
  return recs(result.stock).flatMap((s) => toStock(s) ?? []);
}

export function parseItems(result: Rec): ItemView[] {
  return recs(result.items).flatMap((i) => toItem(i) ?? []);
}

export interface MaterialView {
  item: ItemView;
  qtyPlanned: number | null;
  qtyUsed: number;
  shortage: number;
}

export interface ProjectView {
  id: string;
  name: string;
  notes: string;
  materialCount: number;
  materials: MaterialView[];
}

export function toProject(raw: unknown): ProjectView | null {
  if (!isRec(raw) || str(raw.name) === "") {
    return null;
  }
  const materials = recs(raw.materials).flatMap((m) => {
    const item = toItem(m.item);
    return item
      ? [{ item, qtyPlanned: num(m.qty_planned), qtyUsed: num(m.qty_used) ?? 0, shortage: num(m.shortage) ?? 0 }]
      : [];
  });
  return {
    id: str(raw.id),
    name: str(raw.name),
    notes: str(raw.notes),
    materialCount: num(raw.material_count) ?? materials.length,
    materials,
  };
}

export function parseProjects(result: Rec): ProjectView[] {
  return recs(result.projects).flatMap((p) => toProject(p) ?? []);
}

export interface OccurrenceView {
  scheduledAt: string;
  nextRepeatAt: string;
}

/** A reminder (reminders `mcpReminder`). */
export interface ReminderView {
  id: string;
  spaceId: string;
  message: string;
  repeat: string;
  interval: number;
  weekdays: string[];
  monthDays: number[];
  nthPosition: number | null;
  nthWeekday: string;
  startDate: string;
  until: string;
  count: number;
  time: string;
  timezone: string;
  repeatMinutes: number;
  enabled: boolean;
  finished: boolean;
  nextDueAt: string;
  active: OccurrenceView | null;
}

export function toReminder(raw: unknown): ReminderView | null {
  if (!isRec(raw) || str(raw.message) === "") {
    return null;
  }
  const nth = isRec(raw.nth_weekday) ? raw.nth_weekday : null;
  const active = isRec(raw.active_occurrence) ? raw.active_occurrence : null;
  return {
    id: str(raw.id),
    spaceId: str(raw.space_id),
    message: str(raw.message),
    repeat: str(raw.repeat) || str(raw.schedule_kind) || "once",
    interval: num(raw.interval) ?? 1,
    weekdays: strs(raw.weekdays),
    monthDays: Array.isArray(raw.month_days) ? raw.month_days.flatMap((d) => num(d) ?? []) : [],
    nthPosition: nth ? num(nth.position) : null,
    nthWeekday: nth ? str(nth.weekday) : "",
    startDate: str(raw.start_date),
    until: str(raw.until),
    count: num(raw.count) ?? 0,
    time: str(raw.time),
    timezone: str(raw.time_zone),
    repeatMinutes: num(raw.repeat_minutes) ?? 10,
    enabled: raw.enabled !== false,
    finished: raw.finished === true,
    nextDueAt: str(raw.next_due_at),
    active: active ? { scheduledAt: str(active.scheduled_at), nextRepeatAt: str(active.next_repeat_at) } : null,
  };
}

export function parseReminders(result: Rec): ReminderView[] {
  return recs(result.reminders).flatMap((r) => toReminder(r) ?? []);
}

/** A row of `food_recipe_search`. */
export interface RecipeRowView {
  id: string;
  title: string;
  totalMin: number | null;
  kcal: number | null;
  protein: number | null;
  rating: number | null;
  have: number;
  haveTotal: number;
}

export function parseRecipeRows(result: Rec): RecipeRowView[] {
  return recs(result.items).flatMap((r) =>
    str(r.title) === ""
      ? []
      : [
          {
            id: str(r.id),
            title: str(r.title),
            totalMin: num(r.total_min),
            kcal: num(r.kcal),
            protein: num(r.protein_g),
            rating: num(r.rating),
            have: num(r.have) ?? 0,
            haveTotal: num(r.have_total) ?? 0,
          },
        ],
  );
}

export interface RecipeIngredientView {
  name: string;
  display: string;
  have: string;
}

export interface RecipeView {
  id: string;
  title: string;
  servings: number;
  totalMin: number | null;
  ingredients: RecipeIngredientView[];
  steps: string[];
  have: number;
  haveTotal: number;
}

/** `food_recipe_get`; when the steps come as plain text they are split into paragraphs. */
export function parseRecipe(result: Rec): RecipeView | null {
  if (str(result.title) === "") {
    return null;
  }
  const rawSteps = Array.isArray(result.steps) ? result.steps : [];
  const steps = rawSteps
    .flatMap((s) => (typeof s === "string" ? s.split(/\n+/) : isRec(s) ? [str(s.text)] : []))
    .map((s) => s.trim())
    .filter(Boolean);
  return {
    id: str(result.id),
    title: str(result.title),
    servings: num(result.servings) ?? 0,
    totalMin: num(result.total_min),
    ingredients: recs(result.ingredients).map((i) => ({
      name: str(i.name),
      display: str(i.display),
      have: str(i.have),
    })),
    steps,
    have: num(result.have) ?? 0,
    haveTotal: num(result.have_total) ?? 0,
  };
}

export interface PlanEntryView {
  day: string;
  slot: string;
  title: string;
  status: string;
  recipeId: string;
}

/** `food_plan_get`. */
export function parsePlan(result: Rec): PlanEntryView[] {
  return recs(result.entries).map((e) => ({
    day: str(e.day),
    slot: str(e.slot),
    title: str(e.title),
    status: str(e.status),
    recipeId: str(e.recipe_id),
  }));
}

export interface SuggestView {
  day: string;
  slot: string;
  items: Array<{ recipeId: string; title: string; totalMin: number | null; reasons: string[] }>;
}

/** `food_plan_suggest`: one slot (`items`) or the empty slots of the week (`slots`). */
export function parseSuggest(result: Rec): SuggestView[] {
  const items = (raw: unknown) =>
    recs(raw).map((i) => ({
      recipeId: str(i.recipe_id),
      title: str(i.title),
      totalMin: num(i.total_min),
      reasons: strs(i.reasons),
    }));
  if (Array.isArray(result.slots)) {
    return recs(result.slots).map((s) => ({ day: str(s.day), slot: str(s.slot), items: items(s.items) }));
  }
  if (Array.isArray(result.items)) {
    return [{ day: str(result.day), slot: str(result.slot), items: items(result.items) }];
  }
  return [];
}

export interface ShoppingLineView {
  key: string;
  name: string;
  qty: number | null;
  unit: string;
  more: string[];
  bought: boolean;
  hidden: boolean;
}

/** `food_shopping_list`. */
export function parseShopping(result: Rec): ShoppingLineView[] {
  return recs(result.lines).map((l) => ({
    key: str(l.product_key),
    name: str(l.name),
    qty: num(l.qty),
    unit: str(l.unit),
    more: Array.isArray(l.more) ? l.more.map(str) : [],
    bought: l.bought === true,
    hidden: l.hidden === true,
  }));
}

export interface PantryRowView {
  id: string;
  name: string;
  qty: number | null;
  unit: string;
  level: string;
  location: string;
}

/** `food_pantry_list`. */
export function parsePantry(result: Rec): PantryRowView[] {
  return recs(result.items).map((p) => ({
    id: str(p.id),
    name: str(p.name),
    qty: num(p.qty),
    unit: str(p.unit),
    level: str(p.level),
    location: str(p.location),
  }));
}

/** A changed row of `food_pantry_update`. */
export interface PantryChangeView {
  before: PantryRowView;
  after: PantryRowView;
}

export interface PantryUpdateView {
  batchId: string;
  added: PantryRowView[];
  changed: PantryChangeView[];
  removed: PantryRowView[];
  unchanged: number;
}

/** `food_pantry_update`: only what changed. */
export function parsePantryUpdate(result: Rec): PantryUpdateView {
  const rows = (value: unknown) => parsePantry({ items: value });
  return {
    batchId: str(result.batch_id),
    added: rows(result.added),
    changed: recs(result.changed).flatMap((c) => {
      const [before] = rows([c.before]);
      const [after] = rows([c.after]);
      return before && after ? [{ before, after }] : [];
    }),
    removed: rows(result.removed),
    unchanged: num(result.unchanged) ?? 0,
  };
}

/** `profile_token_create`: the secret is shown once. */
export function parseToken(result: Rec): { token: string; name: string; prefix: string } | null {
  const token = str(result.token);
  if (token === "") {
    return null;
  }
  return { token, name: str(result.name), prefix: str(result.prefix) };
}
