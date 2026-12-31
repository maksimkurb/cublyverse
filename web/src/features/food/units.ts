// Quantity parsing, conversion, scaling and formatting (DESIGN §13).
// Twin of internal/features/food/units/units.go: both are checked against
// internal/features/food/units/testdata/vectors.json and must stay identical.

export type AmountKind = "qty" | "to_taste" | "none" | "raw";

/** Qty/qtyMax are in `unit` (a canonical code, "" = bare count); qtyMax 0 = no range. */
export interface Amount {
  kind: AmountKind;
  qty: number;
  qtyMax: number;
  unit: string;
  text: string;
}

type Dim = "mass" | "volume" | "count";

interface UnitDef {
  code: string;
  dim: Dim;
  base?: number;
  ml?: number;
  forms?: [string, string, string];
  short: string;
  syns?: string[];
}

const defs: UnitDef[] = [
  { code: "g", dim: "mass", base: 1, short: "г", syns: ["г", "гр", "грамм", "грамма", "граммов"] },
  { code: "kg", dim: "mass", base: 1000, short: "кг", syns: ["кг", "килограмм", "килограмма", "килограммов"] },
  { code: "ml", dim: "volume", base: 1, short: "мл", syns: ["мл", "миллилитр", "миллилитра", "миллилитров", "ml"] },
  { code: "l", dim: "volume", base: 1000, short: "л", syns: ["л", "литр", "литра", "литров"] },
  { code: "pcs", dim: "count", short: "шт", syns: ["шт", "штука", "штуки", "штук", "штучка"] },
  { code: "tbsp", dim: "count", ml: 15, short: "ст. л.", syns: ["стл", "столовая ложка", "столовые ложки", "столовых ложек", "стложка", "столл"] },
  { code: "tsp", dim: "count", ml: 5, short: "ч. л.", syns: ["чл", "чайная ложка", "чайные ложки", "чайных ложек", "чложка"] },
  { code: "glass", dim: "count", ml: 250, forms: ["стакан", "стакана", "стаканов"], short: "стак.", syns: ["стак", "стакан", "стакана", "стаканов"] },
  { code: "pinch", dim: "count", forms: ["щепотка", "щепотки", "щепоток"], short: "щепот.", syns: ["щепот", "щепотка", "щепотки", "щепоток"] },
  { code: "clove", dim: "count", forms: ["зубчик", "зубчика", "зубчиков"], short: "зубч.", syns: ["зуб", "зубч", "зубчик", "зубчика", "зубчиков", "зубок", "зубка", "зубков"] },
  { code: "bunch", dim: "count", forms: ["пучок", "пучка", "пучков"], short: "пуч.", syns: ["пуч", "пучок", "пучка", "пучков"] },
  { code: "can", dim: "count", forms: ["банка", "банки", "банок"], short: "бан.", syns: ["бан", "банка", "банки", "банок"] },
  { code: "pack", dim: "count", forms: ["упаковка", "упаковки", "упаковок"], short: "упак.", syns: ["упак", "упаковка", "упаковки", "упаковок"] },
  { code: "packet", dim: "count", forms: ["пакет", "пакета", "пакетов"], short: "пакет.", syns: ["пакет", "пакета", "пакетов", "пакетик", "пакетика", "пакетиков"] },
  { code: "box", dim: "count", forms: ["пачка", "пачки", "пачек"], short: "пач.", syns: ["пач", "пачка", "пачки", "пачек"] },
  { code: "head", dim: "count", forms: ["вилок", "вилка", "вилков"], short: "вилок", syns: ["вилок", "вилка", "вилков"] },
  { code: "bottle", dim: "count", forms: ["бутылка", "бутылки", "бутылок"], short: "бут.", syns: ["бут", "бутылка", "бутылки", "бутылок"] },
  { code: "drop", dim: "count", forms: ["капля", "капли", "капель"], short: "капл.", syns: ["капл", "капля", "капли", "капель"] },
  { code: "slice", dim: "count", forms: ["долька", "дольки", "долек"], short: "дол.", syns: ["дол", "долька", "дольки", "долек", "ломтик", "ломтика", "ломтиков"] },
  { code: "sprig", dim: "count", forms: ["веточка", "веточки", "веточек"], short: "веточ.", syns: ["веточ", "веточка", "веточки", "веточек"] },
  { code: "", dim: "count", short: "" },
];

const byCode = new Map<string, UnitDef>();
const bySyn = new Map<string, UnitDef>();
for (const d of defs) {
  byCode.set(d.code, d);
  for (const s of d.syns ?? []) bySyn.set(compact(s), d);
}

/** Lowercases, maps «ё» to «е» and drops spaces and dots: «ст. л.» and «Ст.л» share a key. */
function compact(s: string): string {
  return s.toLowerCase().replaceAll("ё", "е").replaceAll(" ", "").replaceAll(".", "");
}

function fields(s: string): string[] {
  return s.split(" ").filter((t) => t !== "");
}

/** Resolves a unit string (any synonym) to its canonical code; null when unknown. */
export function lookupUnit(input: string): string | null {
  const s = input.trim();
  if (s === "") return "";
  const hit = bySyn.get(compact(s));
  if (hit) return hit.code;
  const toks = fields(s.replace(/[\t\r\n]+/g, " "));
  if (toks.length < 2) return null;
  let first: UnitDef | undefined;
  for (const t of toks) {
    const d = bySyn.get(compact(t));
    if (!d || (first && d !== first)) return null;
    first = d;
  }
  return first ? first.code : null;
}

const spacesRE = /[ \t\r\n\u00a0\u2009\u202f]+/g;
const entityRE = /&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z]+);/g;
const dotsRangeRE = /(\d) ?\.{2,} ?(\d)/g;
const backslashRE = /(\d)\\(\d)/g;
const commaGapRE = /(\d), (\d)/g;
const V = "(\\d+ \\d+/\\d+|\\d+/\\d+|\\d+(?:[.,]\\d+)?)";
const amountRE = new RegExp(`^${V}(?: ?[-\\u2013\\u2014] ?${V})?(?: ?([\\s\\S]*))?$`);

const namedEntities: Record<string, string> = {
  nbsp: "\u00a0", amp: "&", frac12: "½", frac14: "¼", frac34: "¾", asymp: "≈",
  ndash: "-", mdash: "-", minus: "-",
};

const vulgar: Record<string, string> = {
  "½": "1/2", "⅓": "1/3", "⅔": "2/3", "¼": "1/4", "¾": "3/4", "⅕": "1/5", "⅖": "2/5",
  "⅗": "3/5", "⅘": "4/5", "⅙": "1/6", "⅚": "5/6", "⅛": "1/8", "⅜": "3/8", "⅝": "5/8", "⅞": "7/8",
};

function decodeEntity(m: string): string {
  const name = m.slice(1, -1);
  if (name.startsWith("#")) {
    const hex = name[1] === "x" || name[1] === "X";
    const n = Number.parseInt(name.slice(hex ? 2 : 1), hex ? 16 : 10);
    if (!Number.isFinite(n) || n <= 0 || n > 0x10ffff) return m;
    return String.fromCodePoint(n);
  }
  return namedEntities[name] ?? m;
}

function normalize(raw: string): string {
  let s = raw.replace(entityRE, decodeEntity);
  let b = "";
  for (const ch of s) {
    if (ch === "≈" || ch === "~") b += " ";
    else if (ch === "–" || ch === "—") b += "-";
    else if (vulgar[ch] !== undefined) b += ` ${vulgar[ch]} `;
    else b += ch;
  }
  s = b.replace(spacesRE, " ").trim();
  s = s.replace(dotsRangeRE, "$1-$2");
  s = s.replace(backslashRE, "$1/$2");
  s = s.replace(commaGapRE, "$1,$2");
  return s;
}

function parseValue(s: string): number | null {
  const slash = s.indexOf("/");
  if (slash >= 0) {
    let whole = 0;
    let num = s.slice(0, slash);
    const sp = num.indexOf(" ");
    if (sp >= 0) {
      whole = Number(num.slice(0, sp));
      num = num.slice(sp + 1);
    }
    const n = Number(num);
    const d = Number(s.slice(slash + 1));
    if (Number.isNaN(whole) || Number.isNaN(n) || Number.isNaN(d) || d === 0) return null;
    return whole + n / d;
  }
  const v = Number(s.replace(",", "."));
  return Number.isNaN(v) ? null : v;
}

/** Understands one raw amount string; unreadable input comes back as kind "raw". */
export function parse(raw: string): Amount {
  const text = raw.trim();
  const s = normalize(raw);
  if (s === "") return { kind: "none", qty: 0, qtyMax: 0, unit: "", text };
  if (compact(s.replaceAll("-", "")).includes("вкусу")) {
    return { kind: "to_taste", qty: 0, qtyMax: 0, unit: "", text };
  }
  const rawAmount: Amount = { kind: "raw", qty: 0, qtyMax: 0, unit: "", text };
  const m = amountRE.exec(s);
  if (!m) return rawAmount;
  const qty = parseValue(m[1] as string);
  if (qty === null) return rawAmount;
  let max = 0;
  if (m[2] !== undefined) {
    const v = parseValue(m[2]);
    if (v === null || v < qty) return rawAmount;
    max = v;
  }
  const unit = lookupUnit(m[3] ?? "");
  if (unit === null) return rawAmount;
  return { kind: "qty", qty, qtyMax: max, unit, text };
}

/** Multiplies a quantity (and the range end) by factor; other kinds are unchanged. */
export function scale(a: Amount, factor: number): Amount {
  if (a.kind !== "qty") return a;
  return { ...a, qty: a.qty * factor, qtyMax: a.qtyMax !== 0 ? a.qtyMax * factor : 0 };
}

/** Scaling factor from base to target servings; a non-positive input gives 1. */
export function factor(base: number, target: number): number {
  if (base <= 0 || target <= 0) return 1;
  return target / base;
}

/** Converts qty of unit to grams; pieceGrams/mlGrams of 0 mean unknown. */
export function grams(qty: number, unit: string, pieceGrams: number, mlGrams: number): number | null {
  const d = byCode.get(unit);
  if (!d) return null;
  if (d.dim === "mass") return qty * (d.base as number);
  if (d.dim === "volume") return mlGrams > 0 ? qty * (d.base as number) * mlGrams : null;
  if (d.ml) return mlGrams > 0 ? qty * d.ml * mlGrams : null;
  return pieceGrams > 0 ? qty * pieceGrams : null;
}

/** Rounds g/ml: < 20 whole (min 1), 20–50 step 5, from 50 step 10; half goes up. */
export function roundMass(v: number): number {
  if (v < 20) return Math.max(1, Math.floor(v + 0.5));
  if (v < 50) return Math.floor(v / 5 + 0.5) * 5;
  return Math.floor(v / 10 + 0.5) * 10;
}

/** Rounds a piece-like quantity to the nearest ½, at least ½. */
export function roundCount(v: number): number {
  return Math.max(0.5, Math.floor(v * 2 + 0.5) / 2);
}

function formatTenths(r: number): string {
  const t = Math.trunc((Math.trunc(r) + 50) / 100);
  let s = String(Math.trunc(t / 10));
  if (t % 10 !== 0) s += `,${t % 10}`;
  return s;
}

function massNumber(r: number, big: boolean): string {
  return big ? formatTenths(r) : String(Math.trunc(r));
}

function massRounded(r: number, unit: string, big: boolean): string {
  const [small, large] = unit === "ml" ? ["мл", "л"] : ["г", "кг"];
  return `${massNumber(r, big)} ${big ? large : small}`;
}

/** Renders grams ("g") or millilitres ("ml") after rounding: «470 г», «1 кг», «1,2 л». */
export function formatMass(v: number, unit: "g" | "ml"): string {
  const r = roundMass(v);
  return massRounded(r, unit, r >= 1000);
}

function formatCount(v: number): string {
  const whole = Math.floor(v);
  if (whole === 0) return "½";
  return v - whole >= 0.5 ? `${whole}½` : String(whole);
}

/** Russian plural form; a fractional n takes the genitive singular. */
export function plural(n: number, forms: readonly [string, string, string]): string {
  if (n !== Math.floor(n)) return forms[1];
  const m10 = n % 10;
  const m100 = n % 100;
  if (m10 === 1 && m100 !== 11) return forms[0];
  if (m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14)) return forms[1];
  return forms[2];
}

/**
 * Renders an amount for display after scaling. `short` picks abbreviations
 * («3 зубч.») over full words («3 зубчика»).
 */
export function format(a: Amount, short: boolean): string {
  if (a.kind === "to_taste") return "по вкусу";
  if (a.kind === "none") return "";
  if (a.kind === "raw") return a.text;
  const d = byCode.get(a.unit) as UnitDef;
  if (d.dim !== "count") {
    const base = d.base as number;
    const lo = roundMass(a.qty * base);
    const hi = roundMass(a.qtyMax * base);
    const unit = d.dim === "volume" ? "ml" : "g";
    if (a.qtyMax === 0) return massRounded(lo, unit, lo >= 1000);
    const big = hi >= 1000;
    if (lo === hi) return massRounded(lo, unit, big);
    return `${massNumber(lo, big)}–${massRounded(hi, unit, big)}`;
  }
  const lo = roundCount(a.qty);
  let num = formatCount(lo);
  let last = lo;
  if (a.qtyMax !== 0) {
    const hi = roundCount(a.qtyMax);
    last = hi;
    if (hi !== lo) num += `–${formatCount(hi)}`;
  }
  let word: string;
  if (short) word = d.short;
  else if (d.forms) word = plural(last, d.forms);
  else word = d.short;
  return word === "" ? num : `${num} ${word}`;
}

/** Format plus the weight in brackets for piece-like units: «3 зубч. (15 г)». */
export function formatWithGrams(a: Amount, short: boolean, pieceGrams: number, mlGrams: number): string {
  const s = format(a, short);
  if (a.kind !== "qty" || (byCode.get(a.unit) as UnitDef).dim !== "count") return s;
  const lo = grams(a.qty, a.unit, pieceGrams, mlGrams);
  if (lo === null) return s;
  let g = formatMass(lo, "g");
  if (a.qtyMax !== 0) {
    const hi = grams(a.qtyMax, a.unit, pieceGrams, mlGrams) as number;
    const rlo = roundMass(lo);
    const rhi = roundMass(hi);
    if (rlo !== rhi) {
      const big = rhi >= 1000;
      g = `${massNumber(rlo, big)}–${massRounded(rhi, "g", big)}`;
    } else {
      g = formatMass(hi, "g");
    }
  }
  return `${s} (${g})`;
}

/**
 * Russian short name of a unit code for display («г», «кг», «мл», «л»,
 * «шт», …); an unknown code renders as is, never as an API code.
 */
export function unitShort(code: string): string {
  if (code === "") {
    return "";
  }
  const def = byCode.get(code);
  if (!def) {
    return code;
  }
  return def.short === "" ? code : def.short;
}

const ruQty = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });

/**
 * Display text of a quantity with a unit. Mass and volume are rounded for
 * reading («133,33 г» → «130 г») and switch to kg/l from half a unit
 * («500 г» → «0,5 кг», «1000 мл» → «1 л»); other units keep two decimals.
 */
export function formatQtyUnit(qty: number, unit: string | null | undefined): string {
  const trimmed = (unit ?? "").trim();
  const code = trimmed === "" ? "" : (lookupUnit(trimmed) ?? trimmed);
  const def = byCode.get(code);
  if (def && def.dim !== "count" && qty > 0) {
    const base = roundMass((def.base as number) * qty);
    const small = def.dim === "volume" ? "ml" : "g";
    if (base >= 500) {
      return `${ruQty.format(base / 1000)} ${unitShort(small === "ml" ? "l" : "kg")}`;
    }
    return `${ruQty.format(base)} ${unitShort(small)}`;
  }
  const shown = unitShort(code);
  const num = ruQty.format(Math.round(qty * 100) / 100);
  return shown !== "" ? `${num} ${shown}` : num;
}

/** Unit codes of the segmented picker: the common five. */
export const UNIT_CODES = ["g", "kg", "ml", "l", "pcs"] as const;

/** Russian labels of the unit picker, in API code order. */
export const UNIT_LABELS: Record<(typeof UNIT_CODES)[number], string> = {
  g: "г",
  kg: "кг",
  ml: "мл",
  l: "л",
  pcs: "шт",
};

/**
 * Options of the unit segmented control: the five common units plus the
 * row's current unit when it is another one, so nothing gets lost.
 */
export function unitOptions(current: string): Array<{ value: string; label: string }> {
  const options: Array<{ value: string; label: string }> = UNIT_CODES.map((value) => ({ value, label: UNIT_LABELS[value] }));
  if (current !== "" && !UNIT_CODES.includes(current as (typeof UNIT_CODES)[number])) {
    options.push({ value: current, label: unitShort(current) });
  }
  return options;
}
