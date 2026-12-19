import { describe, expect, it, vi } from "vitest";

import { transcribeAudio } from "./dictation";

describe("transcribeAudio", () => {
  it("posts the recording as JSON and returns the trimmed text", async () => {
    const fetchImpl = vi.fn(async () => new Response(JSON.stringify({ text: " привет " }), { status: 200 }));
    const text = await transcribeAudio(new Blob(["abc"], { type: "audio/webm" }), fetchImpl as unknown as typeof fetch);
    expect(text).toBe("привет");
    const [url, init] = fetchImpl.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/assistant/transcribe");
    expect(JSON.parse(init.body as string)).toEqual({ audio_base64: btoa("abc"), mime: "audio/webm" });
  });

  it("fails on a server error", async () => {
    const fetchImpl = vi.fn(async () => new Response("{}", { status: 503 }));
    await expect(transcribeAudio(new Blob(["x"]), fetchImpl as unknown as typeof fetch)).rejects.toThrow();
  });
});
