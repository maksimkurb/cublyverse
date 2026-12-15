// Voice input sheet (DESIGN §7, stories F9-4 / voice UX v3): the mic button
// of the «Неделя», «Купить», «Дома» and «Рецепты» screens opens a full-height
// Gemini-Live-style conversation: a central orb driven by the live mic level
// (listening/thinking/answering states), a chat thread (live partials inside
// the user bubble, activity lines, streamed assistant bubble, proposal card
// at the turn end), multi-turn by tapping the big mic again. Capture is
// WebAudio PCM16 (mono 16 kHz, resampled from the context rate) streamed to
// `POST /food/voice/stream` while talking. Browsers without streaming
// upload (or a failed stream) fall back to the same PCM as a one-shot WAV
// through `POST /food/voice`; without WebAudio the older MediaRecorder
// path remains. The confirmation reuses `ProposalCard` and applying it keeps
// the sheet (and thread) open for the next turn.

import { useEffect, useRef, useState } from "react";

import { useOptionalUser } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { Button, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { playVoiceTone } from "./feedback";
import { ProposalCard } from "./Proposals";
import {
  blobToBase64,
  canStreamVoiceUpload,
  encodeWAV,
  floatToPCM16,
  frameRMS,
  pickVoiceMime,
  resampleLinear,
  sendFoodVoiceRequest,
  sendFoodVoiceStream,
  useFoodVoiceAvailable,
  useVoiceOnline,
  VoiceSilenceTracker,
  voiceErrorText,
  VOICE_SAMPLE_RATE,
  type FoodVoiceBody,
  type FoodVoiceScreen,
  type FoodVoiceStreamEvent,
} from "./voice";
import type { FoodProposal } from "../../api/client";

/** Russian name of a stream error stage (transcribe/agent/validation). */
function stageLabel(stage: string): string {
  switch (stage) {
    case "transcribe":
      return "распознавание";
    case "agent":
      return "агент";
    case "validation":
      return "проверка";
    default:
      return stage;
  }
}

function formatElapsed(totalSeconds: number): string {
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}:${String(seconds).padStart(2, "0")}`;
}

function micErrorText(cause: unknown): string {
  if (cause instanceof DOMException || (cause !== null && typeof cause === "object" && "name" in cause)) {
    const name = String((cause as { name?: unknown }).name ?? "");
    if (name === "NotAllowedError" || name === "SecurityError") {
      return "Нет доступа к микрофону. Разрешите доступ в настройках браузера.";
    }
    if (name === "NotFoundError" || name === "OverconstrainedError") {
      return "Микрофон не найден на этом устройстве.";
    }
  }
  return "Не удалось включить микрофон.";
}

type AudioContextCtor = typeof AudioContext;

function audioContextCtor(): AudioContextCtor | null {
  if (typeof window === "undefined") {
    return null;
  }
  const holder = window as unknown as { AudioContext?: AudioContextCtor; webkitAudioContext?: AudioContextCtor };
  return holder.AudioContext ?? holder.webkitAudioContext ?? null;
}

/** Recording is possible through WebAudio, or through MediaRecorder. */
function voiceCaptureSupported(): boolean {
  return audioContextCtor() !== null || typeof MediaRecorder !== "undefined";
}

/** One completed conversation turn of the thread (user bubble, the agent
 * activity lines between the bubbles, the streamed assistant bubble and
 * the proposal card rendered at the thread end of that turn). */
interface VoiceTurn {
  id: number;
  userText: string;
  feed: VoiceFeedEntry[];
  reply: string;
  proposal: FoodProposal | null;
  resolved: boolean;
}

type VoiceFeedEntry = { kind: "reasoning"; text: string } | { kind: "tool"; name: string; args: string };

/** Orb/thread phases: idle between turns (thread persists), recording the
 * current utterance, the agent working on it, the text fallback editor,
 * or an error to recover from (edit the transcript or record again). */
type VoicePhase =
  | { name: "idle" }
  | { name: "record" }
  | { name: "working" }
  | { name: "edit" }
  | { name: "error" };

export interface VoiceSheetProps {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  currentUserId: string | null;
  onClose: () => void;
  /** Starts listening as soon as the sheet opens (the mic button flow);
   * the text fallback and tests leave it off. */
  autoStart?: boolean;
}

/**
 * Voice sheet: records, streams the answer, edits the transcript and confirms
 * the proposal. Closed mid-flight, it stops the capture and aborts the fetch.
 */
export function VoiceSheet({ workspaceId, screen, week, currentUserId, onClose, autoStart = false }: VoiceSheetProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<VoicePhase>(() => (voiceCaptureSupported() ? { name: "idle" } : { name: "edit" }));
  const [elapsed, setElapsed] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [partial, setPartial] = useState("");
  const [draft, setDraft] = useState("");
  const [reply, setReply] = useState<string | null>(null);
  const [feed, setFeed] = useState<VoiceFeedEntry[]>([]);
  const [turns, setTurns] = useState<VoiceTurn[]>([]);
  const [showText, setShowText] = useState(false);
  const [level, setLevel] = useState(0);
  const [failure, setFailure] = useState<string | null>(null);
  const [mime] = useState<string | null>(() => pickVoiceMime());
  const [sending, setSending] = useState(false);
  // Mirrors of the transient current-turn values: stream callbacks and the
  // interrupt button read the latest text without stale render closures.
  const transcriptRef = useRef("");
  const partialRef = useRef("");
  const replyRef = useRef("");
  const feedRef = useRef<VoiceFeedEntry[]>([]);
  const levelRef = useRef(0);
  const turnIdRef = useRef(0);
  const threadRef = useRef<HTMLDivElement | null>(null);

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  // WebAudio capture state.
  const ctxRef = useRef<AudioContext | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);
  const sourceRef = useRef<MediaStreamAudioSourceNode | null>(null);
  const analyserRef = useRef<AnalyserNode | null>(null);
  const pcmChunksRef = useRef<Uint8Array[]>([]);
  const pendingRef = useRef<Uint8Array[]>([]);
  const pendingBytesRef = useRef(0);
  const controllerRef = useRef<ReadableStreamDefaultController<Uint8Array> | null>(null);
  const streamingRef = useRef(false);
  const streamFaultRef = useRef(false);
  const streamDoneRef = useRef(false);
  const fallbackUsedRef = useRef(false);
  const recordingRef = useRef(false);
  const silenceTrackerRef = useRef(new VoiceSilenceTracker());
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  function stopTracks() {
    for (const track of streamRef.current?.getTracks() ?? []) {
      track.stop();
    }
    streamRef.current = null;
  }

  function stopTimer() {
    if (timerRef.current !== null) {
      clearInterval(timerRef.current);
      timerRef.current = null;
    }
  }

  function stopWebAudioGraph() {
    try {
      processorRef.current?.disconnect();
    } catch {
      // Already gone.
    }
    try {
      analyserRef.current?.disconnect();
    } catch {
      // Already gone.
    }
    try {
      sourceRef.current?.disconnect();
    } catch {
      // Already gone.
    }
    processorRef.current = null;
    analyserRef.current = null;
    sourceRef.current = null;
    levelRef.current = 0;
    if (mountedRef.current) {
      setLevel(0);
    }
    const ctx = ctxRef.current;
    ctxRef.current = null;
    if (ctx) {
      void ctx.close().catch(() => undefined);
    }
  }

  // Stopping the sheet mid-flight must not leave the mic or fetch running.
  useEffect(
    () => () => {
      stopTimer();
      try {
        recorderRef.current?.stop();
      } catch {
        // Already stopped.
      }
      recorderRef.current = null;
      stopWebAudioGraph();
      abortRef.current?.abort();
      stopTracks();
    },
    [],
  );

  function resetTransient() {
    transcriptRef.current = "";
    partialRef.current = "";
    replyRef.current = "";
    feedRef.current = [];
    setTranscript("");
    setPartial("");
    setReply(null);
    setFeed([]);
  }

  function updateFeed(next: VoiceFeedEntry[]) {
    feedRef.current = next;
    setFeed(next);
  }

  /** Closes the current turn into the thread: the latest partial/transcript
   * becomes the user bubble, the accumulated deltas the assistant bubble,
   * and the proposal (when any) renders a card at that turn's end. */
  function finalizeCurrentTurn(proposal: FoodProposal | null, replyOverride?: string) {
    const userText = (transcriptRef.current || partialRef.current || "").trim();
    const replyText = replyOverride ?? replyRef.current;
    const feedNow = feedRef.current;
    resetTransient();
    if (!userText && replyText.trim() === "" && !proposal) {
      return;
    }
    turnIdRef.current += 1;
    const turn: VoiceTurn = { id: turnIdRef.current, userText, feed: feedNow, reply: replyText, proposal, resolved: false };
    setTurns((prev) => [...prev, turn]);
  }

  async function send(body: FoodVoiceBody) {
    abortRef.current?.abort();
    const aborter = new AbortController();
    abortRef.current = aborter;
    setSending(true);
    setFailure(null);
    resetTransient();
    setPhase({ name: "working" });
    let seenEvent = false;
    const onEvent = (event: import("./voice").FoodVoiceEvent) => {
      if (!mountedRef.current) {
        return;
      }
      seenEvent = true;
      switch (event.kind) {
        case "transcript":
          transcriptRef.current = event.text;
          partialRef.current = "";
          setTranscript(event.text);
          setPartial("");
          setDraft(event.text);
          break;
        case "proposal":
          if (event.proposal.transcript) {
            transcriptRef.current = event.proposal.transcript;
            setTranscript(event.proposal.transcript);
            setDraft(event.proposal.transcript);
          }
          finalizeCurrentTurn(event.proposal);
          setPhase({ name: "idle" });
          break;
        case "reply":
          replyRef.current = event.text;
          setReply(event.text);
          finalizeCurrentTurn(null, event.text);
          setPhase({ name: "idle" });
          break;
        case "error":
          setFailure(voiceErrorText(event.code));
          setPhase({ name: "error" });
          break;
      }
    };
    try {
      await sendFoodVoiceRequest({ spaceId: workspaceId, body, signal: aborter.signal, onEvent });
      if (!mountedRef.current || aborter.signal.aborted) {
        return;
      }
      if (!seenEvent) {
        host.haptic("error");
        setFailure("Пустой ответ сервера. Попробуйте ещё раз.");
        setPhase({ name: "error" });
      }
    } catch (cause) {
      if (!mountedRef.current || aborter.signal.aborted) {
        return;
      }
      host.haptic("error");
      setFailure(cause instanceof Error ? cause.message : "Нет связи с сервером. Проверьте сеть и попробуйте снова.");
      setPhase({ name: "error" });
    } finally {
      if (mountedRef.current) {
        setSending(false);
      }
    }
  }

  /** One-shot fallback: the captured PCM as a WAV through `/food/voice`. */
  function fallbackOneshotWave() {
    if (fallbackUsedRef.current || !mountedRef.current) {
      return;
    }
    fallbackUsedRef.current = true;
    const total = pcmChunksRef.current.reduce((sum, chunk) => sum + chunk.length, 0);
    if (total === 0) {
      setFailure("Пустая запись. Попробуйте ещё раз.");
      setPhase({ name: "error" });
      return;
    }
    const pcm = new Uint8Array(total);
    let offset = 0;
    for (const chunk of pcmChunksRef.current) {
      pcm.set(chunk, offset);
      offset += chunk.length;
    }
    const blob = new Blob([encodeWAV(pcm, VOICE_SAMPLE_RATE) as BlobPart], { type: "audio/wav" });
    void blobToBase64(blob).then(
      (audio_base64) => {
        if (mountedRef.current) {
          void send({ audio_base64, mime: "audio/wav", screen, week });
        }
      },
      () => {
        if (!mountedRef.current) {
          return;
        }
        setFailure("Не удалось прочитать запись. Попробуйте ещё раз.");
        setPhase({ name: "error" });
      },
    );
  }

  function handleStreamEvent(event: FoodVoiceStreamEvent) {
    if (!mountedRef.current) {
      return;
    }
    switch (event.kind) {
      case "partial":
        partialRef.current = event.text;
        setPartial(event.text);
        break;
      case "transcript":
        transcriptRef.current = event.text;
        partialRef.current = "";
        setTranscript(event.text);
        setDraft(event.text);
        setPartial("");
        break;
      case "reasoning": {
        const prev = feedRef.current;
        const last = prev[prev.length - 1];
        updateFeed(last?.kind === "reasoning" ? [...prev.slice(0, -1), { kind: "reasoning", text: last.text + event.text }] : [...prev, { kind: "reasoning", text: event.text }]);
        break;
      }
      case "tool": {
        const prev = feedRef.current;
        const at = prev.findIndex((entry) => entry.kind === "tool" && entry.name === event.name);
        if (at >= 0) {
          const next = [...prev];
          next[at] = { kind: "tool", name: event.name, args: event.args };
          updateFeed(next);
        } else {
          updateFeed([...prev, { kind: "tool", name: event.name, args: event.args }]);
        }
        break;
      }
      case "reply_delta":
        replyRef.current += event.text;
        setReply(replyRef.current);
        break;
      case "retry":
        // The answer was rejected and is being corrected: clear the
        // streamed text and start the bubble over.
        replyRef.current = "";
        setReply("");
        break;
      case "done":
        streamDoneRef.current = true;
        if (event.transcript) {
          transcriptRef.current = event.transcript;
          setDraft(event.transcript);
        }
        finalizeCurrentTurn(event.proposal, event.reply || replyRef.current);
        setPhase({ name: "idle" });
        break;
      case "error": {
        streamDoneRef.current = true;
        // A transcript (or a long partial) stays editable after a stream
        // failure: promote the partial so the «Поправить текст» path works.
        if (transcriptRef.current.trim() === "" && partialRef.current.trim() !== "") {
          transcriptRef.current = partialRef.current;
          setTranscript(partialRef.current);
          setDraft(partialRef.current);
        }
        setFailure(`${voiceErrorText(event.code)}${event.stage ? ` Этап: ${stageLabel(event.stage)}.` : ""}`);
        setPhase({ name: "error" });
        break;
      }
    }
  }

  /** Enqueues buffered PCM (≈250 ms frames) into the upload stream. */
  function flushPending(force: boolean) {
    const controller = controllerRef.current;
    if (!controller || pendingBytesRef.current === 0) {
      return;
    }
    // 4000 samples = 8000 bytes ≈ 250 ms at 16 kHz PCM16.
    if (!force && pendingBytesRef.current < 8000) {
      return;
    }
    const bytes = new Uint8Array(pendingBytesRef.current);
    let offset = 0;
    for (const chunk of pendingRef.current) {
      bytes.set(chunk, offset);
      offset += chunk.length;
    }
    pendingRef.current = [];
    pendingBytesRef.current = 0;
    try {
      controller.enqueue(bytes);
    } catch {
      streamFaultRef.current = true;
    }
  }

  function startStreamUpload() {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controllerRef.current = controller;
      },
    });
    const aborter = new AbortController();
    abortRef.current = aborter;
    streamingRef.current = true;
    streamFaultRef.current = false;
    streamDoneRef.current = false;
    sendFoodVoiceStream({ spaceId: workspaceId, screen, week, body, signal: aborter.signal, onEvent: handleStreamEvent })
      .then(() => {
        if (!mountedRef.current || aborter.signal.aborted || streamDoneRef.current) {
          return;
        }
        // The stream ended without a done/error: one-shot fallback.
        if (!recordingRef.current) {
          fallbackOneshotWave();
        } else {
          streamFaultRef.current = true;
        }
      })
      .catch(() => {
        if (!mountedRef.current || aborter.signal.aborted || streamDoneRef.current) {
          return;
        }
        if (!recordingRef.current) {
          fallbackOneshotWave();
        } else {
          streamFaultRef.current = true;
        }
      });
  }

  // Elapsed-only timer (streaming voice v2): no duration cap — recording
  // ends by the 2 s silence auto-stop or the stop button.
  function startTimer() {
    stopTimer();
    timerRef.current = setInterval(() => {
      setElapsed((prev) => prev + 1);
    }, 1000);
  }

  async function startWebAudio(stream: MediaStream): Promise<boolean> {
    const Ctor = audioContextCtor();
    if (!Ctor) {
      return false;
    }
    let ctx: AudioContext;
    try {
      ctx = new Ctor({ sampleRate: VOICE_SAMPLE_RATE });
    } catch {
      try {
        ctx = new Ctor();
      } catch {
        return false;
      }
    }
    ctxRef.current = ctx;
    pcmChunksRef.current = [];
    pendingRef.current = [];
    pendingBytesRef.current = 0;
    fallbackUsedRef.current = false;
    const source = ctx.createMediaStreamSource(stream);
    const processor = ctx.createScriptProcessor(4096, 1, 1);
    sourceRef.current = source;
    processorRef.current = processor;
    // Live mic level for the orb: an AnalyserNode where the engine has one
    // (fake/minimal contexts fall back to the processor frames themselves).
    let analyser: AnalyserNode | null = null;
    if (typeof ctx.createAnalyser === "function") {
      try {
        analyser = ctx.createAnalyser();
        analyser.fftSize = 512;
        analyserRef.current = analyser;
      } catch {
        analyser = null;
      }
    }
    silenceTrackerRef.current.reset();
    processor.onaudioprocess = (event: AudioProcessingEvent) => {
      const data = event.inputBuffer.getChannelData(0);
      if (analyser) {
        const buffer = new Float32Array(analyser.fftSize);
        analyser.getFloatTimeDomainData(buffer);
        const target = Math.min(1, frameRMS(buffer) * 3);
        levelRef.current += (target - levelRef.current) * 0.45;
      } else {
        const target = Math.min(1, frameRMS(data) * 3);
        levelRef.current += (target - levelRef.current) * 0.45;
      }
      if (mountedRef.current) {
        setLevel(levelRef.current);
      }
      const samples = resampleLinear(data, ctx.sampleRate, VOICE_SAMPLE_RATE);
      const pcm = floatToPCM16(samples);
      pcmChunksRef.current.push(pcm);
      pendingRef.current.push(pcm);
      pendingBytesRef.current += pcm.length;
      if (streamingRef.current) {
        flushPending(false);
      }
      // Auto-stop on pause: 2 s of silence after speech closes the upload
      // stream (the server finalises and the agent phase starts). Guarded
      // by recordingRef so a trailing callback cannot re-stop.
      if (recordingRef.current && silenceTrackerRef.current.feed(samples)) {
        stopRecording();
      }
    };
    if (analyser) {
      source.connect(analyser);
      analyser.connect(processor);
    } else {
      source.connect(processor);
    }
    processor.connect(ctx.destination);
    try {
      await ctx.resume();
    } catch {
      // A suspended context still delivers frames on some engines; the
      // capture itself decides on the first frame.
    }
    recordingRef.current = true;
    if (canStreamVoiceUpload()) {
      try {
        startStreamUpload();
      } catch {
        streamingRef.current = false;
        streamFaultRef.current = true;
      }
    }
    setPhase({ name: "record" });
    startTimer();
    return true;
  }

  function startMediaRecorder(stream: MediaStream) {
    chunksRef.current = [];
    let recorder: MediaRecorder;
    try {
      recorder = mime ? new MediaRecorder(stream, { mimeType: mime }) : new MediaRecorder(stream);
    } catch {
      stopTracks();
      setFailure("Запись не поддерживается в этом браузере. Введите текст.");
      setPhase({ name: "error" });
      return;
    }
    recorderRef.current = recorder;
    recorder.ondataavailable = (event: BlobEvent) => {
      if (event.data.size > 0) {
        chunksRef.current.push(event.data);
      }
    };
    recorder.onstop = () => {
      stopTimer();
      stopTracks();
      recorderRef.current = null;
      const blob = new Blob(chunksRef.current, { type: mime ?? "audio/webm" });
      if (blob.size === 0) {
        setFailure("Пустая запись. Попробуйте ещё раз.");
        setPhase({ name: "error" });
        return;
      }
      void blobToBase64(blob).then(
        (audio_base64) => {
          if (!mountedRef.current) {
            return;
          }
          void send({ audio_base64, mime: mime ?? "audio/webm", screen, week });
        },
        () => {
          if (!mountedRef.current) {
            return;
          }
          setFailure("Не удалось прочитать запись. Попробуйте ещё раз.");
          setPhase({ name: "error" });
        },
      );
    };
    recordingRef.current = true;
    recorder.start();
    setPhase({ name: "record" });
    startTimer();
  }

  const autoStartedRef = useRef(false);
  useEffect(() => {
    if (!autoStart || autoStartedRef.current) {
      return;
    }
    if (!online || !voiceCaptureSupported() || phase.name !== "idle") {
      return;
    }
    autoStartedRef.current = true;
    void startRecording();
    // Runs once on open: later phases are driven by the controls.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const startingRef = useRef(false);
  async function startRecording() {
    if (startingRef.current || recordingRef.current) {
      return;
    }
    startingRef.current = true;
    try {
      await beginRecording();
    } finally {
      startingRef.current = false;
    }
  }

  async function beginRecording() {
    setFailure(null);
    setElapsed(0);
    setDraft("");
    resetTransient();
    streamFaultRef.current = false;
    streamingRef.current = false;
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch (cause) {
      host.haptic("error");
      setFailure(micErrorText(cause));
      setPhase({ name: "error" });
      return;
    }
    streamRef.current = stream;
    host.haptic("selection");
    playVoiceTone("start");
    if (!(await startWebAudio(stream)) && mountedRef.current) {
      startMediaRecorder(stream);
    }
  }

  function stopRecording() {
    if (recordingRef.current) {
      host.haptic("selection");
      playVoiceTone("stop");
    }
    recordingRef.current = false;
    if (processorRef.current || ctxRef.current) {
      stopTimer();
      stopWebAudioGraph();
      stopTracks();
      if (streamingRef.current && !streamFaultRef.current && !fallbackUsedRef.current) {
        flushPending(true);
        try {
          controllerRef.current?.close();
        } catch {
          // Already closed.
        }
        controllerRef.current = null;
        setPhase({ name: "working" });
      } else {
        streamingRef.current = false;
        controllerRef.current = null;
        fallbackOneshotWave();
      }
      return;
    }
    try {
      recorderRef.current?.stop();
    } catch {
      recordingRef.current = false;
      setFailure("Не удалось остановить запись.");
      setPhase({ name: "error" });
    }
  }

  /** Interrupt while the agent works: abort the fetch/stream, keep whatever
   * partial transcript (and partial reply) already arrived as thread bubbles,
   * and return to the idle orb. */
  function interruptWork() {
    abortRef.current?.abort();
    finalizeCurrentTurn(null);
    setSending(false);
    setFailure(null);
    setPhase({ name: "idle" });
  }

  function resolveTurn(id: number) {
    setTurns((prev) => prev.map((turn) => (turn.id === id ? { ...turn, resolved: true } : turn)));
  }

  const orbState = phase.name === "record" ? "listening" : phase.name === "working" ? (replyRef.current || reply ? "answering" : "thinking") : "idle";
  const orbLabel =
    orbState === "listening" ? "Слушаю…" : orbState === "thinking" ? "Думаю…" : orbState === "answering" ? "Отвечаю…" : "Нажмите микрофон и говорите";
  const currentUserText = transcript || partial;
  const textEditorOpen = phase.name === "edit" || (showText && phase.name !== "record" && phase.name !== "working");

  // Keep the newest bubble in view as partials/replies stream in.
  useEffect(() => {
    const node = threadRef.current;
    if (node) {
      node.scrollTop = node.scrollHeight;
    }
  }, [turns, partial, transcript, reply, feed, phase]);

  /** Agent activity lines between the user and assistant bubbles of a turn:
   * reasoning muted, tool calls with their (truncated) accumulated args. */
  function renderFeed(entries: VoiceFeedEntry[]) {
    if (entries.length === 0) {
      return null;
    }
    return (
      <ul className="food-voice__feed" aria-label="Ход работы агента">
        {entries.map((entry, index) =>
          entry.kind === "reasoning" ? (
            <li key={index} className="food-voice__feed-reasoning" title={entry.text}>
              💭 {entry.text}
            </li>
          ) : (
            <li key={index} className="food-voice__feed-tool" title={`${entry.name} ${entry.args}`}>
              ⚙ {entry.name} {entry.args.slice(0, 80)}
              {entry.args.length > 80 ? "…" : ""}
            </li>
          ),
        )}
      </ul>
    );
  }

  const micDisabled = (phase.name === "idle" || phase.name === "edit" || phase.name === "error") && !online;

  return (
    <Sheet title="Голосовой ввод" onClose={onClose} className="cv-sheet--voice">
      <div className="food-voice">
        <div className="food-voice__orb-area">
          <div
            aria-hidden="true"
            className={`food-voice__orb food-voice__orb--${orbState}`}
            style={orbState === "listening" ? { transform: `scale(${1 + level * 0.35})` } : undefined}
          >
            <span className="food-voice__orb-ring food-voice__orb-ring--1" />
            <span className="food-voice__orb-ring food-voice__orb-ring--2" />
          </div>
          <p className="food-voice__orb-label" role="status" aria-live="polite">
            {orbLabel}
          </p>
          {phase.name === "record" && <p className="food-voice__timer">{formatElapsed(elapsed)}</p>}
        </div>

        <div className="food-voice__thread" ref={threadRef}>
          {turns.map((turn) => (
            <div key={turn.id} className="food-voice__turn">
              {turn.userText && <p className="food-voice__bubble food-voice__bubble--user">{turn.userText}</p>}
              {renderFeed(turn.feed)}
              {turn.reply && <p className="food-voice__bubble food-voice__bubble--assistant">{turn.reply}</p>}
              {turn.proposal && !turn.resolved && (
                <ProposalCard spaceId={workspaceId} proposal={turn.proposal} currentUserId={currentUserId} onResolved={() => resolveTurn(turn.id)} />
              )}
              {turn.proposal && turn.resolved && <p className="food-voice__resolved">Предложение обработано</p>}
            </div>
          ))}

          {(phase.name === "record" || phase.name === "working" || phase.name === "error") && (
            <div className="food-voice__turn">
              {currentUserText && (
                <p aria-live="polite" className={`food-voice__bubble food-voice__bubble--user${phase.name === "record" ? " food-voice__bubble--live" : ""}`}>
                  {currentUserText}
                </p>
              )}
              {renderFeed(feed)}
              {reply && (
                <p aria-live="polite" className="food-voice__bubble food-voice__bubble--assistant">
                  {reply}
                </p>
              )}
            </div>
          )}
        </div>

        {phase.name === "error" && (
          <div className="food-voice__error">
            <Notice tone="error" title="Голос не сработал">
              <span>{failure ?? "Попробуйте ещё раз."}</span>
            </Notice>
            <span className="food-dialog__actions">
              {(transcript || partial) && (
                <Button
                  onClick={() => {
                    setDraft(transcript || partial);
                    setPhase({ name: "edit" });
                  }}
                >
                  Поправить текст
                </Button>
              )}
              {voiceCaptureSupported() && (
                <Button disabled={!online} onClick={() => void startRecording()}>
                  Записать заново
                </Button>
              )}
            </span>
          </div>
        )}

        {textEditorOpen && (
          <div className="food-voice__text-editor">
            {!voiceCaptureSupported() && (
              <p className="page__state">Запись не поддерживается в этом браузере — введите просьбу текстом.</p>
            )}
            <label className="cv-field">
              <span className="cv-field__label">Текст просьбы</span>
              <textarea
                className="cv-input"
                value={draft}
                maxLength={1000}
                rows={4}
                placeholder="Например: замени пятницу на что-то быстрое"
                onChange={(event) => setDraft(event.target.value)}
              />
            </label>
            <span className="food-dialog__actions">
              <Button
                variant="primary"
                loading={sending}
                disabled={draft.trim() === "" || !online}
                onClick={() => void send({ text: draft.trim(), screen, week })}
              >
                Отправить
              </Button>
            </span>
          </div>
        )}

        <div className="food-voice__controls">
          {voiceCaptureSupported() && (
            <button
              type="button"
              className={`food-voice__big-mic food-voice__big-mic--${orbState}`}
              aria-label={phase.name === "record" ? "Стоп" : phase.name === "working" ? "Остановить" : "Начать запись"}
              disabled={micDisabled}
              onClick={() => {
                if (phase.name === "record") {
                  stopRecording();
                } else if (phase.name === "working") {
                  interruptWork();
                } else {
                  void startRecording();
                }
              }}
            >
              {phase.name === "working" ? <span className="food-voice__stop-square" aria-hidden="true" /> : <IconMic size={28} aria-hidden="true" />}
            </button>
          )}
          {voiceCaptureSupported() && (
            <button
              type="button"
              className="food-voice__text-toggle"
              aria-pressed={textEditorOpen}
              onClick={() => {
                if (phase.name === "edit") {
                  setPhase({ name: "idle" });
                  setShowText(false);
                } else {
                  setShowText((value) => !value);
                }
              }}
            >
              Текст
            </button>
          )}
        </div>
        {!online && phase.name !== "record" && phase.name !== "working" && <p className="page__state">Нужна сеть.</p>}
      </div>
    </Sheet>
  );
}

export interface VoiceMicProps {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  /** `inline` is the text button of the other screens; `fab` is the round 56px floating button of the week cluster. */
  variant?: "inline" | "fab";
  /** FAB only: slides the button away (scrolling down) without unmounting the sheet. */
  hidden?: boolean;
}

/**
 * Mic button of one food screen. Hidden without `features.food_voice`;
 * disabled offline with a «нужна сеть» note.
 */
export function VoiceMic({ workspaceId, screen, week, variant = "inline", hidden = false }: VoiceMicProps) {
  const available = useFoodVoiceAvailable();
  const online = useVoiceOnline();
  const currentUserId = useOptionalUser()?.id ?? null;
  const [open, setOpen] = useState(false);
  if (!available) {
    return null;
  }
  return (
    <>
      {variant === "fab" ? (
        <button
          type="button"
          className={hidden ? "voice-mic--fab voice-mic--fab--hidden" : "voice-mic--fab"}
          disabled={!online}
          tabIndex={hidden ? -1 : undefined}
          aria-hidden={hidden || undefined}
          title={online ? "Голосовой ввод" : "Нужна сеть"}
          aria-label={online ? "Голосовой ввод" : "Голосовой ввод (нужна сеть)"}
          onClick={() => setOpen(true)}
        >
          <IconMic size={24} aria-hidden="true" />
        </button>
      ) : (
        <Button
          size="s"
          variant="ghost"
          disabled={!online}
          title={online ? "Голосовой ввод" : "Нужна сеть"}
          aria-label={online ? "Голосовой ввод" : "Голосовой ввод (нужна сеть)"}
          onClick={() => setOpen(true)}
        >
          <IconMic aria-hidden="true" /> Голосом
        </Button>
      )}
      {open && (
        <VoiceSheet
          workspaceId={workspaceId}
          screen={screen}
          week={week}
          currentUserId={currentUserId}
          onClose={() => setOpen(false)}
          autoStart
        />
      )}
    </>
  );
}
