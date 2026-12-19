import { describe, expect, it } from "vitest";

import { cleanForSpeech, SentenceSplitter } from "./speech";

describe("SentenceSplitter", () => {
  it("returns sentences as they complete and the rest on flush", () => {
    const splitter = new SentenceSplitter();
    expect(splitter.push("Привет! Как")).toEqual(["Привет!"]);
    expect(splitter.push("Привет! Как дела? Хорошо")).toEqual(["Как дела?"]);
    expect(splitter.flush("Привет! Как дела? Хорошо")).toEqual(["Хорошо"]);
  });

  it("cuts a long run without a full stop at a comma", () => {
    const splitter = new SentenceSplitter();
    const text = `${"слово, ".repeat(45)}ещё слова`;
    const out = splitter.push(text);
    expect(out.length).toBe(1);
    expect(out[0].endsWith(",")).toBe(true);
  });

  it("skips pieces without letters", () => {
    expect(new SentenceSplitter().push("... \n")).toEqual([]);
  });
});

describe("cleanForSpeech", () => {
  it("drops markdown, links and emoji", () => {
    expect(cleanForSpeech("**Готово** 🎉 см. [тут](https://x.y) `код`")).toBe("Готово см. тут код");
  });
});
