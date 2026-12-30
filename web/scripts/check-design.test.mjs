import { describe, expect, it } from "vitest";

import { checkCss, checkTsx, countByPair, formatBaseline, grown, lowered } from "./check-design.mjs";

const codes = (violations) => violations.map((violation) => violation.code);
const css = (text, path = "features/x/x.css") => codes(checkCss(text, path));
const tsx = (text, path = "features/x/X.tsx") => codes(checkTsx(text, path));

describe("check-design: CSS rules", () => {
  it.each([
    ["D1", ".x { margin: 0 20px; }", ".x { margin: 0 var(--sheet-side) 1px; }"],
    ["D2", ".x { border-radius: 18px; }", ".x { border-radius: calc(var(--r-m) + var(--sp-1)) var(--r-m) 0 50%; }"],
    ["D3", ".x { font-size: 13px; }", ".x { font-size: var(--fs-s); }\n.y { font-size: inherit; }"],
    ["D4", ".x { color: #fff; }", ".x { --x-line: #257de0; color: var(--x-line); }"],
    ["D5", ".x .cv-btn { min-width: 44px; }", ".x .cv-btn { margin-top: 0; flex: 1; }"],
    ["D6", ".x-tile { min-height: 72px; }", ".x-head { min-height: 72px; }"],
  ])("%s rejects the bad example and accepts the good one", (code, bad, good) => {
    expect(css(bad)).toEqual([code]);
    expect(css(good)).toEqual([]);
  });

  it("D9 wants the field colour, 1px, around anything pressed or typed into", () => {
    for (const bad of [
      ".x-btn { border: 1px solid var(--kb-line); }",
      ".x button { border: var(--border); }",
      ".x-day[aria-pressed] { border-color: var(--line-soft); }",
      ".x-tile { cursor: pointer; border: 1px solid var(--line); }",
      ".cv-check { border: 1.5px solid var(--kb-field-line); }",
    ]) {
      expect(css(bad, "styles.css"), bad).toEqual(["D9"]);
    }
    for (const good of [
      ".x-btn { border: 1px solid var(--kb-field-line); border-top: 1px solid var(--kb-line); }",
      ".x-btn[aria-pressed] { border-color: var(--line-strong); }",
      ".x-card { border: 1px solid var(--kb-line); }",
    ]) {
      expect(css(good, "styles.css"), good).toEqual([]);
    }
    expect(css(".x-btn { border: 1.5px solid var(--cook-line); }", "features/food/cook.css")).toEqual([]);
  });

  it("checks radius and font size in the UI kit but not the section rules", () => {
    expect(css(".x { margin: 8px; color: #fff; border-radius: 3px; font-size: 9px; }", "ui/x.css")).toEqual(["D2", "D3"]);
    expect(css(".cv-btn { min-width: 44px; }", "styles.css")).toEqual([]);
  });

  it("leaves auth, lab and the kubi kit alone, and the cook palette", () => {
    for (const path of ["auth/gate.css", "lab/lab.css", "ui/kubi/kubi.css"]) {
      expect(css(".x { border-radius: 3px; }", path)).toEqual([]);
    }
    expect(css(".x { color: #fff; }", "features/food/cook.css")).toEqual([]);
  });

  it("reads through comments, media queries and multi-line values", () => {
    const text = "/* margin: 9px; { */\n@media (min-width: 860px) {\n  .x,\n  .y {\n    padding:\n      8px 0;\n  }\n}\n";
    expect(checkCss(text, "features/x/x.css")).toEqual([
      { path: "features/x/x.css", line: 5, code: "D1", text: "padding: 8px 0" },
    ]);
  });

  it("skips an excused line only when a reason is given", () => {
    expect(css(".x { gap: 6px; /* design-ok: the chart axis */ }")).toEqual([]);
    expect(css(".x { gap: 6px; /* design-ok: */ }")).toEqual(["D1"]);
    expect(css(".x .cv-btn { /* design-ok: cook mode */\n  width: 52px;\n}")).toEqual([]);
  });
});

describe("check-design: TSX rules", () => {
  it.each([
    ['<ul className="card-list" />', '<ul className="cv-card food-card" />'],
    ['<p className={open ? "page__subtitle" : ""} />', '<p className="kb-group" />'],
    ['<label className="cv-btn cv-btn--outline" />', '<label className="cv-btnish" />'],
    ['<Button variant="ghost">x</Button>', '<Button variant="outline">x</Button>'],
    ['<Button variant={on ? "solid" : "outline"}>x</Button>', '<Button variant={on ? "primary" : "outline"}>x</Button>'],
    ['<Button size="s">x</Button>', "<Icon size={20} />"],
  ])("D7 rejects %s", (bad, good) => {
    expect(tsx(bad)).toEqual(["D7"]);
    expect(tsx(good)).toEqual([]);
  });

  it("D8 rejects a bare plus and accepts one with a word", () => {
    const bad = '<button type="button" onClick={() => add(a > b)}>\n  <IconPlus size={20} />\n</button>';
    const good = "<button onClick={add}><IconPlus aria-hidden /> <span>Блюдо</span></button>";
    expect(tsx(bad)).toEqual(["D8"]);
    expect(tsx('<Button aria-label="Добавить"><IconPlus />{" "}</Button>')).toEqual(["D8"]);
    expect(tsx(good)).toEqual([]);
  });

  it("does not check the UI kit, comments or tests", () => {
    expect(tsx('<Button size="s" />', "ui/controls.tsx")).toEqual([]);
    expect(tsx('<Button size="s" />', "features/x/X.test.tsx")).toEqual([]);
    expect(tsx('// <Button size="s">\n{/* <Button size="s"> */}')).toEqual([]);
    expect(tsx('<Button size="s">x</Button> {/* design-ok: a dense toolbar */}')).toEqual([]);
  });
});

describe("check-design: baseline", () => {
  const counts = countByPair(checkCss(".x { margin: 8px; font-size: 9px; }", "features/x/x.css"));

  it("fails on a grown or new pair only", () => {
    expect(grown(counts, { "features/x/x.css D1": 1, "features/x/x.css D3": 2 })).toEqual([]);
    expect(grown(counts, { "features/x/x.css D1": 1 })).toEqual(["features/x/x.css D3"]);
  });

  it("only shrinks and keeps a cleared pair, so branches merge", () => {
    const next = lowered(counts, { "features/x/x.css D1": 3, "features/y.css D2": 2 });
    expect(next).toEqual({ "features/x/x.css D1": 1, "features/y.css D2": 0 });
    expect(formatBaseline(next)).toBe('{\n  "features/x/x.css D1": 1,\n\n  "features/y.css D2": 0\n}\n');
  });
});
