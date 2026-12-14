// Voice input sheet (DESIGN §7, story F9-4): the mic button of the «Неделя»,
// «Купить», «Дома» and «Рецепты» screens. Capture is WebAudio PCM16 (mono
// 16 kHz, resampled from the context rate) streamed to
// `POST /food/voice/stream` while talking — partial transcript on screen,
// streamed reply, then the proposal card. Browsers without streaming
// upload (or a failed stream) fall back to the same PCM as a one-shot WAV
// through `POST /food/voice`; without WebAudio the older MediaRecorder
// path remains. The confirmation reuses `ProposalCard`.

import { useEffect, useRef, useState } from "react";

import { useOptionalUser } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { Button, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { ProposalCard } from "./Proposals";
import {
  blobToBase64,
  canStreamVoiceUpload,
  encodeWAV,
  floatToPCM16,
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

type VoicePhase =
  | { name: "record" }
  | { name: "working" }
  | { name: "edit" }
  | { name: "proposal" }
  | { name: "reply" }
  | { name: "error" };

export interface VoiceSheetProps {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  currentUserId: string | null;
  onClose: () => void;
}

/**
 * Voice sheet: records, streams the answer, edits the transcript and confirms
 * the proposal. Closed mid-flight, it stops the capture and aborts the fetch.
 */
export function VoiceSheet({ workspaceId, screen, week, currentUserId, onClose }: VoiceSheetProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<VoicePhase>(() => (voiceCaptureSupported() ? { name: "record" } : { name: "edit" }));
  const [elapsed, setElapsed] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [partial, setPartial] = useState("");
  const [draft, setDraft] = useState("");
  const [proposal, setProposal] = useState<FoodProposal | null>(null);
  const [reply, setReply] = useState<string | null>(null);
  const [feed, setFeed] = useState<Array<{ kind: "reasoning"; text: string } | { kind: "tool"; name: string; args: string }>>([]);
  const [failure, setFailure] = useState<string | null>(null);
  const [mime] = useState<string | null>(() => pickVoiceMime());
  const [sending, setSending] = useState(false);

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  // WebAudio capture state.
  const ctxRef = useRef<AudioContext | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);
  const sourceRef = useRef<MediaStreamAudioSourceNode | null>(null);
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
      sourceRef.current?.disconnect();
    } catch {
      // Already gone.
    }
    processorRef.current = null;
    sourceRef.current = null;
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

  async function send(body: FoodVoiceBody) {
    abortRef.current?.abort();
    const aborter = new AbortController();
    abortRef.current = aborter;
    setSending(true);
    setFailure(null);
    setProposal(null);
    setReply(null);
    setFeed([]);
    setPhase({ name: "working" });
    let seenEvent = false;
    const onEvent = (event: import("./voice").FoodVoiceEvent) => {
      if (!mountedRef.current) {
        return;
      }
      seenEvent = true;
      switch (event.kind) {
        case "transcript":
          setTranscript(event.text);
          setDraft(event.text);
          break;
        case "proposal":
          setProposal(event.proposal);
          if (event.proposal.transcript) {
            setTranscript(event.proposal.transcript);
            setDraft(event.proposal.transcript);
          }
          setPhase({ name: "proposal" });
          break;
        case "reply":
          setReply(event.text);
          setPhase({ name: "reply" });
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
        setPartial(event.text);
        break;
      case "transcript":
        setTranscript(event.text);
        setDraft(event.text);
        setPartial("");
        break;
      case "reasoning":
        setFeed((prev) => {
          const last = prev[prev.length - 1];
          if (last?.kind === "reasoning") {
            return [...prev.slice(0, -1), { kind: "reasoning", text: last.text + event.text }];
          }
          return [...prev, { kind: "reasoning", text: event.text }];
        });
        break;
      case "tool":
        setFeed((prev) => {
          const at = prev.findIndex((entry) => entry.kind === "tool" && entry.name === event.name);
          if (at >= 0) {
            const next = [...prev];
            next[at] = { kind: "tool", name: event.name, args: event.args };
            return next;
          }
          return [...prev, { kind: "tool", name: event.name, args: event.args }];
        });
        break;
      case "reply_delta":
        setReply((prev) => (prev ?? "") + event.text);
        break;
      case "done":
        streamDoneRef.current = true;
        setTranscript(event.transcript);
        setDraft(event.transcript);
        setPartial("");
        if (event.proposal) {
          setProposal(event.proposal);
          setPhase({ name: "proposal" });
        } else {
          setReply(event.reply);
          setPhase({ name: "reply" });
        }
        break;
      case "error": {
        streamDoneRef.current = true;
        // A transcript (or a long partial) stays editable after a stream
        // failure: promote the partial so the «Поправить текст» path works.
        if (transcript.trim() === "" && partial.trim() !== "") {
          setTranscript(partial);
          setDraft(partial);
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
    silenceTrackerRef.current.reset();
    processor.onaudioprocess = (event: AudioProcessingEvent) => {
      const data = event.inputBuffer.getChannelData(0);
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
    source.connect(processor);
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

  async function startRecording() {
    setFailure(null);
    setElapsed(0);
    setTranscript("");
    setPartial("");
    setDraft("");
    setProposal(null);
    setReply(null);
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
    if (!(await startWebAudio(stream)) && mountedRef.current) {
      startMediaRecorder(stream);
    }
  }

  function stopRecording() {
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

  function cancelWork() {
    abortRef.current?.abort();
    setSending(false);
    setPhase({ name: "record" });
  }

  // Recording starts with the sheet: one tap on the mic opens it and goes.
  const autoStarted = useRef(false);
  useEffect(() => {
    if (!autoStarted.current && phase.name === "record" && voiceCaptureSupported()) {
      autoStarted.current = true;
      void startRecording();
    }
    // Starts once per sheet; the draft effect below owns the rest.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const title = phase.name === "record" ? "Слушаю…" : phase.name === "working" ? "Думаю…" : "Голосовой ввод";

  return (
    <Sheet title={title} onClose={onClose}>
      <div className="cv-form">
        {phase.name === "record" && (
          <>
            <p className="page__state" role="status">
              Запись {formatElapsed(elapsed)}. Скажите, что изменить.{" "}
              <span aria-hidden="true" className="food-voice__dots">
                {"●".repeat((elapsed % 3) + 1)}
              </span>
            </p>
            {partial && (
              <p className="food-proposal__transcript" role="status">
                «{partial}»
              </p>
            )}
            <span className="food-dialog__actions">
              <Button variant="primary" onClick={stopRecording}>
                Стоп
              </Button>
              <Button variant="ghost" onClick={onClose}>
                Отмена
              </Button>
            </span>
          </>
        )}

        {phase.name === "working" && (
          <>
            <p className="page__state" role="status">
              {transcript ? `Расшифровка: «${transcript}»` : partial ? `«${partial}»` : sending ? "Распознаю…" : "Отправлено."}
            </p>
            {feed.length > 0 && (
              <ul className="food-voice__feed" aria-label="Ход работы агента">
                {feed.map((entry, index) =>
                  entry.kind === "reasoning" ? (
                    <li key={index} className="food-voice__feed-reasoning">
                      {entry.text}
                    </li>
                  ) : (
                    <li key={index} className="food-voice__feed-tool">
                      ⚙ {entry.name} {entry.args.slice(0, 80)}
                      {entry.args.length > 80 ? "…" : ""}
                    </li>
                  ),
                )}
              </ul>
            )}
            {reply && <p className="food-proposal__reply">{reply}</p>}
            <span className="food-dialog__actions">
              <Button variant="ghost" onClick={cancelWork}>
                Отмена
              </Button>
            </span>
          </>
        )}

        {phase.name === "edit" && (
          <>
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
              {voiceCaptureSupported() && (
                <Button disabled={!online} onClick={() => void startRecording()}>
                  Записать заново
                </Button>
              )}
              <Button variant="ghost" onClick={onClose}>
                Закрыть
              </Button>
            </span>
            {!online && <p className="page__state">Нужна сеть.</p>}
          </>
        )}

        {phase.name === "proposal" && proposal && (
          <ProposalCard spaceId={workspaceId} proposal={proposal} currentUserId={currentUserId} onResolved={onClose} />
        )}

        {phase.name === "reply" && (
          <>
            {transcript && <p className="food-proposal__transcript">«{transcript}»</p>}
            <p className="food-proposal__reply">{reply}</p>
            <span className="food-dialog__actions">
              <Button onClick={onClose}>Закрыть</Button>
            </span>
          </>
        )}

        {phase.name === "error" && (
          <>
            <Notice tone="error" title="Голос не сработал">
              <span>{failure ?? "Попробуйте ещё раз."}</span>
            </Notice>
            {transcript && <p className="food-proposal__transcript">«{transcript}»</p>}
            <span className="food-dialog__actions">
              {transcript && (
                <Button
                  onClick={() => {
                    setDraft(transcript);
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
              <Button variant="ghost" onClick={onClose}>
                Закрыть
              </Button>
            </span>
            {!online && <p className="page__state">Нужна сеть.</p>}
          </>
        )}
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
}

/**
 * Mic button of one food screen. Hidden without `features.food_voice`;
 * disabled offline with a «нужна сеть» note.
 */
export function VoiceMic({ workspaceId, screen, week, variant = "inline" }: VoiceMicProps) {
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
          className="voice-mic--fab"
          disabled={!online}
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
      {open && <VoiceSheet workspaceId={workspaceId} screen={screen} week={week} currentUserId={currentUserId} onClose={() => setOpen(false)} />}
    </>
  );
}
