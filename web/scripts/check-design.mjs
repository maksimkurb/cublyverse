// The automatic part of docs/DESIGN_CODE.md (section 7): reads CSS and TSX and
// rejects what bypasses the design tokens and the shared components.
//
//   node scripts/check-design.mjs            fail when violations grew
//   node scripts/check-design.mjs --update   lower the baseline to what is left
//
// While the sections are being redone, design-baseline.json holds the number of
// violations per "file code" pair. It may only shrink; a missing baseline is
// created from the current state by --update.

import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const HINTS = {
  D1: "use --sp-* or --sheet-side",
  D2: "use var(--r-s|m|l), 50% or 0",
  D3: "use var(--fs-*) or inherit",
  D4: "use --kb-*, --accent*, --ok*, --warn* or --danger*",
  D5: "do not restyle a shared component: add a variant in ui/",
  D6: "use .kb-row instead of a new kind of row",
  D7: "use the shared component instead of an old class or variant",
  D8: "an add button says what it adds",
  D9: "a bordered control takes 1px var(--kb-field-line)",
};

/** Classes of the shared components; a section may only place them. */
const SHARED =
  /\.(kb-row|kb-rows|kb-group|kb-chips|kb-chip|kb-ring|kb-link|cv-btn|cv-add|cv-input|cv-segmented|cv-iconbtn|cv-sheet|cv-empty|cv-search|cv-stepper|badge)(?![A-Za-z0-9])/;
/** Selectors of what is pressed or typed into; `cursor: pointer` tells the rest. */
const CONTROL =
  /(^|[\s>+~(,])(button|input|select|textarea)(?![\w-])|\.[\w-]*(btn|button|input|select|field|search|chip|check|stepper|toggle|__send|__step|__action|__close|day)[\w-]*|aria-pressed|data-aui="Button"/i;
const BORDER = /^border(-color)?$/;
/** Colours of dividers and card edges: too pale for the outline of a control. */
const HAIRLINE = /var\(--(kb-line|line|line-soft|kb-off|border)(?![\w-])/;
const PLACEMENT = new Set(["grid-area", "order", "margin-top", "flex"]);
const ROWISH = /\.[\w-]*(row|list|item|tile|card)[\w-]*/i;
const SPACING = /^(padding|margin|gap|row-gap|column-gap)(-\w+)*$/;
const RADIUS = /^border(-\w+)*-radius$/;
const COLOR = /#[0-9a-fA-F]{3,8}\b|\b(rgb|hsl)a?\(/;
const OLD_CLASS = /(?<![\w-])(card|card-list|page__subtitle|page__heading|cv-btn)(?![\w-])/;

/** `F`: sections; `U`: the UI kit and the global layer; null: not checked. */
export function areaOf(path) {
  if (/^(auth|lab)\/|^ui\/kubi\//.test(path)) {
    return null;
  }
  if (/^(features|profile|assistant)\//.test(path)) {
    return "F";
  }
  return path.startsWith("ui/") || path === "styles.css" ? "U" : null;
}

/** Blanks out comments and keeps the line numbers; says which lines are excused. */
export function stripComments(text, { lineComments }) {
  const excused = new Set();
  let out = "";
  let line = 1;
  let quote = "";
  let i = 0;
  const blank = (end) => {
    const comment = text.slice(i, end);
    const reason = /design-ok:\s*([^*\n]*)/.exec(comment);
    const lines = comment.split("\n");
    if (reason && reason[1].trim() !== "") {
      for (let n = 0; n < lines.length; n++) {
        excused.add(line + n);
      }
    }
    out += lines.map((part) => " ".repeat(part.length)).join("\n");
    line += lines.length - 1;
    i = end;
  };
  while (i < text.length) {
    const char = text[i];
    if (quote) {
      // A plain string never crosses a line: an apostrophe in JSX text ends here.
      if (char === "\\") {
        out += text.slice(i, i + 2);
        i += 2;
        continue;
      }
      if (char === quote || (char === "\n" && quote !== "`")) {
        quote = "";
      }
    } else if (char === "/" && text[i + 1] === "*") {
      const end = text.indexOf("*/", i + 2);
      blank(end < 0 ? text.length : end + 2);
      continue;
    } else if (lineComments && char === "/" && text[i + 1] === "/" && text[i - 1] !== ":") {
      const end = text.indexOf("\n", i);
      blank(end < 0 ? text.length : end);
      continue;
    } else if (char === '"' || char === "'" || char === "`") {
      quote = char;
    }
    if (char === "\n") {
      line++;
    }
    out += char;
    i++;
  }
  return { code: out, excused };
}

/** The rule blocks of a stylesheet with their declarations. */
function parseCss(code) {
  const blocks = [];
  const open = [];
  let buffer = "";
  let line = 1;
  let start = 0;
  const flush = () => {
    const at = buffer.indexOf(":");
    const block = open[open.length - 1];
    if (block && at > 0) {
      block.declarations.push({
        property: buffer.slice(0, at).trim().toLowerCase(),
        value: buffer.slice(at + 1).trim().replace(/\s+/g, " "),
        from: start,
        to: line,
      });
    }
    buffer = "";
    start = 0;
  };
  for (const char of code) {
    if (char === "{") {
      const block = { selector: buffer.trim().replace(/\s+/g, " "), from: start || line, to: line, declarations: [] };
      open.push(block);
      blocks.push(block);
      buffer = "";
      start = 0;
    } else if (char === ";") {
      flush();
    } else if (char === "}") {
      flush();
      open.pop();
    } else {
      if (!start && !/\s/.test(char)) {
        start = line;
      }
      buffer += char;
      if (char === "\n") {
        line++;
      }
    }
  }
  return blocks;
}

function radiusIsToken(value) {
  const rest = value
    .replace(/!important/g, "")
    .replace(/var\(--(r|sp)-[\w-]+\)/g, " ")
    .replace(/\bcalc\b|[()+*/]|\s-\s/g, " ")
    .split(/\s+/)
    .filter((part) => part !== "" && part !== "0" && part !== "50%" && part !== "inherit");
  return rest.length === 0;
}

export function checkCss(text, path) {
  const area = areaOf(path);
  if (!area) {
    return [];
  }
  const { code, excused } = stripComments(text, { lineComments: false });
  const found = [];
  const skip = (from, to) => {
    for (let n = from; n <= to; n++) {
      if (excused.has(n)) {
        return true;
      }
    }
    return false;
  };
  const report = (code_, from, to, text_) => {
    if (!skip(from, to)) {
      found.push({ path, line: from, code: code_, text: text_ });
    }
  };
  const section = area === "F";
  const ownPalette = path === "features/food/cook.css";
  for (const block of parseCss(code)) {
    if (block.selector.startsWith("@")) {
      // @media and friends hold rules, not declarations; @font-face is free.
      continue;
    }
    const control =
      !ownPalette &&
      (CONTROL.test(block.selector) || block.declarations.some((d) => d.property === "cursor" && d.value === "pointer"));
    for (const { property, value, from, to } of block.declarations) {
      const shown = `${property}: ${value}`;
      if (section && SPACING.test(property) && (value.match(/\d*\.?\d+px/g) ?? []).some((n) => ![0, 1].includes(parseFloat(n)))) {
        report("D1", from, to, shown);
      }
      if (RADIUS.test(property) && !radiusIsToken(value)) {
        report("D2", from, to, shown);
      }
      if (property === "font-size" && !/^(var\(--fs-[\w-]+\)|inherit)( !important)?$/.test(value)) {
        report("D3", from, to, shown);
      }
      if (section && !ownPalette && !property.startsWith("--") && COLOR.test(value)) {
        report("D4", from, to, shown);
      }
      // A one-sided border is a divider, not an outline, so only these two.
      if (control && BORDER.test(property)) {
        const thick = value.includes("var(--kb-field-line)") && !value.startsWith("1px ") && property === "border";
        if (HAIRLINE.test(value) || thick) {
          report("D9", from, to, shown);
        }
      }
    }
    if (!section) {
      continue;
    }
    if (SHARED.test(block.selector) && block.declarations.some((d) => !PLACEMENT.has(d.property))) {
      report("D5", block.from, block.to, block.selector);
    }
    const height = block.declarations.find((d) => d.property === "min-height");
    if (height && ROWISH.test(block.selector) && !skip(height.from, height.to)) {
      report("D6", block.from, block.to, `${block.selector} { min-height: ${height.value} }`);
    }
  }
  return found;
}

/** The index after the brace or quote that closes the one at `from`. */
function skipValue(code, from) {
  const first = code[from];
  if (first === '"' || first === "'") {
    const end = code.indexOf(first, from + 1);
    return end < 0 ? code.length : end + 1;
  }
  let depth = 0;
  for (let i = from; i < code.length; i++) {
    if (code[i] === "{") {
      depth++;
    } else if (code[i] === "}" && --depth === 0) {
      return i + 1;
    }
  }
  return code.length;
}

/** Every `name=…` attribute with the string literals inside its value. */
function attributes(code, name) {
  const found = [];
  for (const match of code.matchAll(new RegExp(`(?<![\\w-])${name}=(?=["'{])`, "g"))) {
    const from = match.index + match[0].length;
    const value = code.slice(from, skipValue(code, from));
    const literals = [...value.matchAll(/"([^"]*)"|'([^']*)'|`([^`]*)`/g)].map((m) => m[1] ?? m[2] ?? m[3]);
    found.push({ index: match.index, value, literals });
  }
  return found;
}

/** `<button>` and `<Button>` elements with what stands between their tags. */
function buttons(code) {
  const found = [];
  for (const match of code.matchAll(/<([Bb]utton)(?=[\s>])/g)) {
    let i = match.index + match[0].length;
    while (i < code.length && code[i] !== ">") {
      i = code[i] === "{" || code[i] === '"' || code[i] === "'" ? skipValue(code, i) : i + 1;
    }
    if (code[i - 1] === "/") {
      continue;
    }
    const end = code.indexOf(`</${match[1]}>`, i);
    if (end > 0) {
      found.push({ index: match.index, body: code.slice(i + 1, end) });
    }
  }
  return found;
}

/** Whether anything but tags and blank expressions is left: that is the word. */
function hasText(body) {
  let rest = "";
  for (let i = 0; i < body.length; ) {
    if (body[i] === "<") {
      i++;
      while (i < body.length && body[i] !== ">") {
        i = body[i] === "{" || body[i] === '"' || body[i] === "'" ? skipValue(body, i) : i + 1;
      }
      i++;
    } else {
      rest += body[i++];
    }
  }
  return rest.replace(/\{\s*(["'`])\s*\1\s*\}/g, "").replace(/[\s+]/g, "") !== "";
}

export function checkTsx(text, path) {
  if (/^(ui|auth|lab)\/|\.test\.tsx$/.test(path)) {
    return [];
  }
  const { code, excused } = stripComments(text, { lineComments: true });
  const found = [];
  const report = (rule, index, shown) => {
    const line = code.slice(0, index).split("\n").length;
    if (!excused.has(line)) {
      found.push({ path, line, code: rule, text: shown.replace(/\s+/g, " ") });
    }
  };
  for (const { index, value, literals } of attributes(code, "className")) {
    if (literals.some((literal) => OLD_CLASS.test(literal))) {
      report("D7", index, `className=${value}`);
    }
  }
  for (const [name, old] of [
    ["variant", /^(solid|ghost)$/],
    ["size", /^s$/],
  ]) {
    for (const { index, value, literals } of attributes(code, name)) {
      if (literals.some((literal) => old.test(literal))) {
        report("D7", index, `${name}=${value}`);
      }
    }
  }
  for (const { index, body } of buttons(code)) {
    if (body.includes("<IconPlus") && !hasText(body)) {
      report("D8", index, "<IconPlus> without a word");
    }
  }
  return found;
}

export function countByPair(violations) {
  const counts = {};
  for (const { path, code } of violations) {
    const pair = `${path} ${code}`;
    counts[pair] = (counts[pair] ?? 0) + 1;
  }
  return counts;
}

/** The pairs that have more violations than the baseline allows. */
export function grown(counts, baseline) {
  return Object.keys(counts)
    .filter((pair) => counts[pair] > (baseline[pair] ?? 0))
    .sort();
}

/** The baseline lowered to the current counts; it never rises. */
export function lowered(counts, baseline) {
  return Object.fromEntries(Object.keys(baseline).map((pair) => [pair, Math.min(baseline[pair], counts[pair] ?? 0)]));
}

/**
 * One line per pair with a blank line between, sorted, and a pair that reached
 * zero stays: branches that lower different pairs then merge without conflicts.
 */
export function formatBaseline(baseline) {
  const lines = Object.keys(baseline)
    .sort()
    .map((pair) => `  ${JSON.stringify(pair)}: ${baseline[pair]}`);
  return `{\n${lines.join(",\n\n")}\n}\n`;
}

export function collect(src) {
  return readdirSync(src, { recursive: true })
    .map((name) => String(name).split(sep).join("/"))
    .filter((name) => /\.(css|tsx)$/.test(name))
    .sort()
    .flatMap((path) => {
      const text = readFileSync(join(src, path), "utf8");
      return path.endsWith(".css") ? checkCss(text, path) : checkTsx(text, path);
    });
}

function main(args) {
  const scripts = dirname(fileURLToPath(import.meta.url));
  const src = join(scripts, "../src");
  const file = join(scripts, "design-baseline.json");
  const violations = collect(src);
  const counts = countByPair(violations);
  const exists = existsSync(file);
  const baseline = exists ? JSON.parse(readFileSync(file, "utf8")) : {};
  const update = args.includes("--update");

  if (update && !exists) {
    writeFileSync(file, formatBaseline(counts));
    console.log(`check-design: created ${relative(process.cwd(), file)} with ${violations.length} violations`);
    return 0;
  }

  const failed = grown(counts, baseline);
  if (update) {
    writeFileSync(file, formatBaseline(lowered(counts, baseline)));
  }
  for (const pair of failed) {
    console.error(`\n${pair}: ${counts[pair]} violations, ${baseline[pair] ?? 0} allowed (${HINTS[pair.split(" ").pop()]})`);
    for (const { path, line, code, text } of violations) {
      if (`${path} ${code}` === pair) {
        console.error(`  ${path}:${line} ${code} ${text}`);
      }
    }
  }
  if (failed.length > 0) {
    console.error("\ncheck-design: see docs/DESIGN_CODE.md; a justified exception is marked /* design-ok: reason */");
    return 1;
  }
  const spare = Object.keys(baseline).reduce((sum, pair) => sum + Math.max(0, baseline[pair] - (counts[pair] ?? 0)), 0);
  const note = spare > 0 && !update ? `; the baseline can shrink by ${spare} (--update)` : "";
  console.log(`check-design: ok, ${violations.length} known violations left${note}`);
  return 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main(process.argv.slice(2));
}
