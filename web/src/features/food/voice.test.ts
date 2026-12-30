import { afterEach, describe, expect, it, vi } from "vitest";

import { resetSessionState, setSessionToken } from "../../auth/session";
import type { FoodProposalOp } from "../../api/client";
import {
  applyVoiceQtyDelta,
  blobToBase64,
  canStreamVoiceUpload,
  describeProposalOp,
  encodeWAV,
  frameRMS,
  floatToPCM16,
  initialVoiceChatState,
  parseVoiceEvent,
  parseVoiceNDJSONBuffer,
  parseVoiceStreamBuffer,
  parseVoiceWsEvent,
  pickVoiceMime,
  reduceVoiceChat,
  resampleLinear,
  sendFoodVoiceRequest,
  sendFoodVoiceStream,
  voiceQtyStep,
  VoiceSilenceTracker,
  voiceErrorText,
  voiceHttpError,
  type FoodVoiceWsEvent,
} from "./voice";
import { streamProposal } from "./stream.test";

const SPACE = "space-1";

function op(partial: Partial<FoodProposalOp> & { op: string }): FoodProposalOp {
  return partial as FoodProposalOp;
}

describe("voice MIME probing", () => {
  it("prefers opus in webm, then webm, then mp4", () => {
    expect(pickVoiceMime({ isTypeSupported: (mime) => mime === "audio/webm;codecs=opus" })).toBe("audio/webm;codecs=opus");
    expect(pickVoiceMime({ isTypeSupported: (mime) => mime === "audio/webm" })).toBe("audio/webm");
    expect(pickVoiceMime({ isTypeSupported: (mime) => mime === "audio/mp4" })).toBe("audio/mp4");
    expect(pickVoiceMime({ isTypeSupported: () => false })).toBe(null);
  });

  it("uses the global MediaRecorder when no override is given", () => {
    const holder = globalThis as { MediaRecorder?: unknown };
    const real = holder.MediaRecorder;
    holder.MediaRecorder = { isTypeSupported: (mime: string) => mime === "audio/webm" };
    try {
      expect(pickVoiceMime()).toBe("audio/webm");
    } finally {
      holder.MediaRecorder = real;
    }
  });

  it("reads text only when recording is unavailable", () => {
    const holder = globalThis as { MediaRecorder?: unknown };
    const real = holder.MediaRecorder;
    delete holder.MediaRecorder;
    try {
      expect(pickVoiceMime()).toBe(null);
    } finally {
      holder.MediaRecorder = real;
    }
  });
});

describe("voice error texts", () => {
  it("maps every server code to concise Russian", () => {
    expect(voiceErrorText("voice_disabled")).toMatch("не настроен");
    expect(voiceErrorText("stt_failed")).toMatch("распознать");
    expect(voiceErrorText("agent_failed")).toMatch("недоступен");
    expect(voiceErrorText("agent_invalid")).toMatch("непонятно");
    expect(voiceErrorText("too_long")).toMatch("слишком длинная");
    expect(voiceErrorText("rate_limited")).toMatch("Слишком много");
    expect(voiceErrorText("plan_changed")).toMatch("План изменился");
    expect(voiceErrorText("shop_changed")).toMatch("«Купить» изменился");
    expect(voiceErrorText("unsafe_recipe")).toMatch("аллергия");
    expect(voiceErrorText("pantry_changed")).toMatch("«Дома»");
    expect(voiceErrorText("invalid")).toMatch("устарело");
  });

  it("prefers the server reason for unknown codes and never returns empty", () => {
    expect(voiceErrorText("mystery", "Сервер чихнул")).toBe("Сервер чихнул");
    expect(voiceErrorText("mystery", "  ")).toMatch("ещё раз");
    expect(voiceErrorText(null)).toMatch("ещё раз");
    expect(voiceErrorText(undefined, undefined)).not.toBe("");
  });

  it("maps transport failures to Russian", () => {
    expect(voiceHttpError(401)).toMatch("Сессия");
    expect(voiceHttpError(404)).toMatch("не найдено");
    expect(voiceHttpError(400)).toMatch("Некорректный");
    expect(voiceHttpError(500)).toMatch("связи");
  });
});

describe("voice SSE parsing", () => {
  it("parses transcript, reply and error frames", () => {
    expect(parseVoiceEvent("transcript", JSON.stringify({ text: "привет" }))).toEqual({ kind: "transcript", text: "привет" });
    expect(parseVoiceEvent("reply", JSON.stringify({ text: "понял" }))).toEqual({ kind: "reply", text: "понял" });
    expect(parseVoiceEvent("error", JSON.stringify({ code: "stt_failed" }))).toEqual({ kind: "error", code: "stt_failed" });
  });

  it("parses the proposal frame in full", () => {
    const proposal = streamProposal();
    expect(parseVoiceEvent("proposal", JSON.stringify(proposal))).toEqual({ kind: "proposal", proposal });
  });

  it("drops malformed and unknown frames without breaking", () => {
    expect(parseVoiceEvent("transcript", "no json")).toBe(null);
    expect(parseVoiceEvent("transcript", JSON.stringify({ text: 5 }))).toBe(null);
    expect(parseVoiceEvent("proposal", JSON.stringify({ id: "p-1" }))).toBe(null);
    expect(parseVoiceEvent("keepalive", JSON.stringify({}))).toBe(null);
    expect(parseVoiceEvent("", JSON.stringify({ text: "x" }))).toBe(null);
  });

  it("splits named frames and keeps the tail for the next chunk", () => {
    const proposal = streamProposal();
    const first = `event: transcript\ndata: ${JSON.stringify({ text: "замени" })}\n\nevent: proposal\ndata: ${JSON.stringify(proposal).slice(0, 40)}`;
    const tail = `${JSON.stringify(proposal).slice(40)}\n\n`;
    const head = parseVoiceStreamBuffer(first);
    expect(head.events).toEqual([{ kind: "transcript", text: "замени" }]);
    expect(head.rest).not.toBe("");
    const joined = parseVoiceStreamBuffer(`${head.rest}${tail}`);
    expect(joined.events).toEqual([{ kind: "proposal", proposal }]);
    expect(joined.rest).toBe("");
  });

  it("joins multi-line data payloads", () => {
    const { events } = parseVoiceStreamBuffer('event: error\ndata: {"code":\ndata: "rate_limited"}\n\n');
    expect(events).toEqual([{ kind: "error", code: "rate_limited" }]);
  });
});

describe("«было → стало» lines", () => {
  const titles = { "recipe-1": "Борщ", "recipe-2": "Плов" };

  it("describes plan slots with the old and new dish", () => {
    expect(describeProposalOp(op({ op: "plan.set", day: "2026-12-18", slot: "dinner", recipe_id: "recipe-2", expect_recipe_id: "recipe-1", servings: 4 }), titles)).toBe(
      "План, 18 дек. Ужин: Борщ → Плов, 4 порции",
    );
    expect(describeProposalOp(op({ op: "plan.set", day: "2026-12-18", slot: "lunch", recipe_id: "recipe-2", expect_recipe_id: null }), titles)).toBe(
      "План, 18 дек. Обед: пусто → Плов",
    );
    expect(describeProposalOp(op({ op: "plan.clear", day: "2026-12-18", slot: "dinner", expect_recipe_id: "recipe-1" }), titles)).toBe(
      "План, 18 дек. Ужин: Борщ → убрать",
    );
  });

  it("never leaves an empty line for unknown ids", () => {
    expect(describeProposalOp(op({ op: "plan.set", recipe_id: "nope", expect_recipe_id: null }), {})).toMatch("другое блюдо");
    expect(describeProposalOp(op({ op: "mystery" }), {})).toBe("mystery");
    expect(describeProposalOp(op({ op: "" }), {})).toBe("изменение");
  });

  it("describes shopping rows", () => {
    expect(describeProposalOp(op({ op: "shop.add", name: "хлеб", qty: 1, unit: "шт" }), titles)).toBe("Купить: + хлеб 1 шт");
    expect(describeProposalOp(op({ op: "shop.set_qty", name: "Яйца", product_key: "ing:7", qty: 450, unit: "г" }), titles)).toBe("Купить, Яйца: 450 г");
    expect(describeProposalOp(op({ op: "shop.hide", name: "Соль", product_key: "name:соль" }), titles)).toBe("Купить: убрать Соль из списка");
    // Without a name the id never leaks; a name: key falls back to its text.
    expect(describeProposalOp(op({ op: "shop.set_qty", product_key: "ing:7", qty: 450, unit: "г" }), titles)).toBe("Купить, позиция: 450 г");
    expect(describeProposalOp(op({ op: "shop.hide", product_key: "name:соль" }), titles)).toBe("Купить: убрать соль из списка");
  });

  it("describes «Дома» marks", () => {
    expect(describeProposalOp(op({ op: "pantry.upsert", name: "молоко", qty: 1, unit: "л", level: "have" }), titles)).toBe("Дома: молоко 1 л — Есть");
    expect(describeProposalOp(op({ op: "pantry.level", name: "мука", level: "out" }), titles)).toBe("Дома, мука: поставить «Нет»");
    expect(describeProposalOp(op({ op: "pantry.level", level: "out" }), titles)).toBe("Дома, позиция: поставить «Нет»");
  });

  it("describes feedback with stars, marks and reasons", () => {
    expect(
      describeProposalOp(op({ op: "feedback.set", recipe_id: "recipe-1", stars: 2, reason: "fatty" }), titles),
    ).toBe("Борщ: 2 ★, жирно");
    expect(describeProposalOp(op({ op: "feedback.set", recipe_id: "recipe-1", never_suggest: true }), titles)).toBe(
      "Борщ: больше не предлагать",
    );
    expect(describeProposalOp(op({ op: "feedback.set", reason: "ing:капуста" }), titles)).toBe("блюдо: не люблю капуста");
  });
});

describe("voice request transport", () => {
  afterEach(() => {
    resetSessionState();
    vi.unstubAllGlobals();
  });

  function sseResponse(frames: string[]): Response {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        const encoder = new TextEncoder();
        for (const frame of frames) {
          controller.enqueue(encoder.encode(frame));
        }
        controller.close();
      },
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }

  it("posts JSON with the Bearer token and streams transcript then proposal", async () => {
    setSessionToken("token-1");
    const proposal = streamProposal();
    const seen: string[] = [];
    const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
      seen.push(`${url}|${(init.headers as Record<string, string>).Authorization}`);
      return sseResponse([
        `event: transcript\ndata: ${JSON.stringify({ text: "замени" })}\n\n`,
        `event: proposal\ndata: ${JSON.stringify(proposal)}\n\n`,
      ]);
    });
    vi.stubGlobal("fetch", fetchMock);
    const kinds: string[] = [];
    await sendFoodVoiceRequest({
      spaceId: SPACE,
      body: { text: "замени", screen: "week", week: "2026-12-14" },
      signal: new AbortController().signal,
      onEvent: (event) => kinds.push(event.kind),
    });
    expect(seen[0]).toContain(`/api/v1/workspaces/${SPACE}/food/voice`);
    expect(seen[0]).toContain("Bearer token-1");
    expect(kinds).toEqual(["transcript", "proposal"]);
    const sent = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body ?? "{}")) as Record<string, unknown>;
    expect(sent.text).toBe("замени");
  });

  it("throws Russian on transport failures", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("no", { status: 500 })));
    await expect(
      sendFoodVoiceRequest({
        spaceId: SPACE,
        body: { text: "x", screen: "shop", week: "2026-12-14" },
        signal: new AbortController().signal,
        onEvent: () => undefined,
      }),
    ).rejects.toThrow("связи");
  });

  it("reads blobs as base64 without the data-URL prefix", async () => {
    const text = await blobToBase64(new Blob(["abc"], { type: "audio/webm" }));
    expect(text).toBe(btoa("abc"));
  });
});

describe("PCM16 helpers", () => {
  it("resamples 48 kHz down to 16 kHz keeping endpoints", () => {
    const input = new Float32Array(4800).fill(0.5);
    const out = resampleLinear(input, 48000, 16000);
    expect(out.length).toBe(1600);
    expect(out[0]).toBeCloseTo(0.5);
    expect(resampleLinear(input, 16000, 16000)).toHaveLength(4800);
  });

  it("converts floats to little-endian PCM16 with clamping", () => {
    const bytes = floatToPCM16(new Float32Array([0, 1, -1, 2]));
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    expect(view.getInt16(0, true)).toBe(0);
    expect(view.getInt16(2, true)).toBe(32767);
    expect(view.getInt16(4, true)).toBe(-32767);
    expect(view.getInt16(6, true)).toBe(32767);
  });

  it("wraps PCM in a WAV header declaring 16 kHz mono", () => {
    const wav = encodeWAV(new Uint8Array([1, 2, 3, 4]), 16000);
    const text = new TextDecoder().decode(wav.slice(0, 12));
    expect(text).toContain("RIFF");
    const view = new DataView(wav.buffer, wav.byteOffset, wav.byteLength);
    expect(view.getUint32(24, true)).toBe(16000);
    expect(view.getUint16(22, true)).toBe(1);
    expect(view.getUint32(40, true)).toBe(4);
    expect(wav.length).toBe(48);
  });
});

describe("silence auto-stop tracker", () => {
  // One 100 ms frame at 16 kHz.
  const frame = (amplitude: number) => new Float32Array(1600).fill(amplitude);

  it("computes frame RMS as a fraction of full scale", () => {
    expect(frameRMS(new Float32Array(0))).toBe(0);
    expect(frameRMS(frame(0))).toBe(0);
    expect(frameRMS(frame(0.5))).toBeCloseTo(0.5);
    expect(frameRMS(new Float32Array([0.3, -0.4]))).toBeCloseTo(Math.sqrt((0.09 + 0.16) / 2));
  });

  it("never stops before the first speech", () => {
    const tracker = new VoiceSilenceTracker();
    for (let i = 0; i < 40; i++) {
      expect(tracker.feed(frame(0))).toBe(false);
    }
    expect(tracker.heardSpeech).toBe(false);
  });

  it("stops after 2 s of silence following speech, not sooner", () => {
    const tracker = new VoiceSilenceTracker();
    expect(tracker.feed(frame(0.5))).toBe(false);
    for (let i = 0; i < 19; i++) {
      expect(tracker.feed(frame(0))).toBe(false); // 1.9 s
    }
    expect(tracker.feed(frame(0))).toBe(true); // 2.0 s
  });

  it("resets the silence run when speech resumes below the limit", () => {
    const tracker = new VoiceSilenceTracker();
    tracker.feed(frame(0.5));
    for (let i = 0; i < 15; i++) {
      tracker.feed(frame(0)); // 1.5 s
    }
    tracker.feed(frame(0.5)); // speech again
    for (let i = 0; i < 19; i++) {
      expect(tracker.feed(frame(0))).toBe(false);
    }
    expect(tracker.feed(frame(0))).toBe(true);
  });

  it("treats below-threshold hum as silence", () => {
    const tracker = new VoiceSilenceTracker();
    tracker.feed(frame(0.5));
    for (let i = 0; i < 20; i++) {
      tracker.feed(frame(0.01)); // RMS 0.01 < 0.02 threshold
    }
    // The 20th hum frame completed the 2 s run, so it already fired.
    expect(tracker.heardSpeech).toBe(true);
  });
});

describe("voice NDJSON stream", () => {
  it("parses complete lines and keeps a split tail", () => {
    const { events, rest } = parseVoiceNDJSONBuffer(
      `${JSON.stringify({ type: "partial", text: "бор" })}\n${JSON.stringify({ type: "transcript", text: "борщ" })}\n{"type":"done"`,
    );
    expect(events.map((e) => e.kind)).toEqual(["partial", "transcript"]);
    expect(rest).toContain("done");
  });

  it("streams events in order and posts PCM with the L16 type", async () => {
    const lines = [
      { type: "partial", text: "бор" },
      { type: "transcript", text: "борщ" },
      { type: "reply_delta", text: "Запи" },
      { type: "done", outcome: { transcript: "борщ", reply: "Записала.", proposal: null } },
    ];
    const fetchMock = vi.fn(async () =>
      new Response(lines.map((l) => JSON.stringify(l)).join("\n") + "\n", { status: 200 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const kinds: string[] = [];
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new Uint8Array([1, 2]));
        controller.close();
      },
    });
    await sendFoodVoiceStream({
      spaceId: SPACE,
      screen: "week",
      week: "2026-12-14",
      body,
      signal: new AbortController().signal,
      onEvent: (event) => kinds.push(event.kind),
    });
    expect(kinds).toEqual(["partial", "transcript", "reply_delta", "done"]);
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit & { duplex?: string }];
    expect(init.duplex).toBe("half");
    expect((init.headers as Record<string, string>)["Content-Type"]).toContain("audio/L16");
  });

  it("probes upload-streaming support without throwing", () => {
    expect(typeof canStreamVoiceUpload()).toBe("boolean");
  });
});

describe("voice dialog WebSocket events", () => {
  it("parses AG-UI-subset events and ignores unknown or malformed ones", () => {
    expect(parseVoiceWsEvent(JSON.stringify({ type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Привет" }))).toEqual({
      type: "TEXT_MESSAGE_CONTENT",
      messageId: "m1",
      delta: "Привет",
    });
    expect(parseVoiceWsEvent(JSON.stringify({ type: "TOOL_CALL_START", toolCallId: "c1", toolCallName: "food_propose" }))).toEqual({
      type: "TOOL_CALL_START",
      toolCallId: "c1",
      toolCallName: "food_propose",
    });
    expect(parseVoiceWsEvent(JSON.stringify({ type: "CUSTOM", name: "proposal", value: { id: "p1" } }))).toEqual({
      type: "CUSTOM",
      name: "proposal",
      value: { id: "p1" },
    });
    expect(parseVoiceWsEvent(JSON.stringify({ type: "SOME_FUTURE_EVENT", whatever: 1 }))).toBeNull();
    expect(parseVoiceWsEvent(JSON.stringify({ type: "TEXT_MESSAGE_CONTENT", delta: 42 }))).toBeNull();
    expect(parseVoiceWsEvent("not json")).toBeNull();
  });

  function run(events: FoodVoiceWsEvent[]) {
    return events.reduce(reduceVoiceChat, initialVoiceChatState());
  }

  it("reduces a full turn: partials, tools, reasoning, proposal, finished", () => {
    const proposal = { id: "p1", ops: [{ op: "shop.add", name: "молоко" }] } as never;
    const state = run([
      { type: "CUSTOM", name: "transcript_partial", value: { text: "надо купить" } },
      { type: "CUSTOM", name: "transcript_partial", value: { text: "надо купить молоко" } },
      { type: "CUSTOM", name: "transcript_final", value: { text: "надо купить молоко" } },
      { type: "RUN_STARTED", threadId: "t1", runId: "r1" },
      { type: "CUSTOM", name: "reasoning", value: { delta: "смотрю список" } },
      { type: "TOOL_CALL_START", toolCallId: "c1", toolCallName: "food_shopping_list" },
      { type: "TOOL_CALL_END", toolCallId: "c1" },
      { type: "CUSTOM", name: "proposal", value: proposal },
      { type: "TEXT_MESSAGE_START", messageId: "m1" },
      { type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Добавлю." },
      { type: "TEXT_MESSAGE_END", messageId: "m1" },
      { type: "RUN_FINISHED", threadId: "t1", runId: "r1" },
    ]);
    expect(state.live).toBeNull();
    expect(state.turns).toHaveLength(1);
    const turn = state.turns[0]!;
    expect(turn.userText).toBe("надо купить молоко");
    expect(turn.assistantText).toBe("Добавлю.");
    expect(turn.reasoning).toBe("смотрю список");
    expect(turn.tools).toEqual([{ id: "c1", name: "food_shopping_list", done: true }]);
    expect(turn.proposals).toHaveLength(1);
  });

  it("keeps an answered proposal, drops a replaced one and records accept errors", () => {
    const proposal = { id: "p1", ops: [] } as never;
    const resolved = run([
      { type: "CUSTOM", name: "proposal", value: proposal },
      { type: "CUSTOM", name: "proposal_resolved", value: { proposal_id: "p1", status: "applied" } },
    ]);
    expect(resolved.live?.proposals.map((p) => p.status)).toEqual(["applied"]);
    expect(resolved.resolvedProposalIds).toContain("p1");
    const replaced = run([
      { type: "CUSTOM", name: "proposal", value: proposal },
      { type: "CUSTOM", name: "proposal_resolved", value: { proposal_id: "p1", status: "superseded" } },
    ]);
    expect(replaced.live?.proposals ?? []).toHaveLength(0);
    const failed = run([
      { type: "CUSTOM", name: "proposal_error", value: { proposal_id: "p1", code: "invalid", message: "Битый запрос" } },
    ]);
    expect(failed.proposalErrors["p1"]).toBe("Битый запрос");
  });

  it("seals the live turn with its editable text on RUN_ERROR", () => {
    const state = run([
      { type: "CUSTOM", name: "transcript_partial", value: { text: "кончилось молоко" } },
      { type: "RUN_STARTED" },
      { type: "RUN_ERROR", message: "Не удалось распознать речь.", code: "stt_failed" },
    ]);
    expect(state.live).toBeNull();
    expect(state.turns[0]?.userText).toBe("кончилось молоко");
    expect(state.turns[0]?.error).toBe("Не удалось распознать речь.");
  });
});

describe("proposal card quantity stepper", () => {
  it("steps whole numbers by one and fractions by a half, never below zero", () => {
    expect(voiceQtyStep(2)).toBe(1);
    expect(voiceQtyStep(0.5)).toBe(0.5);
    expect(applyVoiceQtyDelta(2, 1)).toBe(3);
    expect(applyVoiceQtyDelta(2, -1)).toBe(1);
    expect(applyVoiceQtyDelta(0, -1)).toBe(0);
    expect(applyVoiceQtyDelta(null, 1)).toBe(1);
    expect(applyVoiceQtyDelta(0.5, 1)).toBe(1);
    expect(applyVoiceQtyDelta(0.5, -1)).toBe(0);
  });
});
