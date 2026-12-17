// Voice dialog sheet (DESIGN §7, spec items 1.2–1.5): a full-height chat
// over one WebSocket conversation (`/food/voice/ws`) — live partial
// transcripts in the user bubble, streamed assistant text (AG-UI
// TEXT_MESSAGE_*), tool status lines, an optional collapsible
// «Размышления» block, and proposal cards edited locally then accepted
// over the socket (the server validates again). The mic stays open for
// the next turn; a text input is always available. If the socket cannot
// be opened, recording falls back to the one-shot `POST /food/voice`
// WAV upload (the server keeps that endpoint as fallback).

import { lazy, Suspense, useEffect, useReducer, useRef, useState } from "react";

import { describeApiError } from "../../api/errors";
import { useOptionalUser } from "../../auth/AuthProvider";
import { getSessionToken } from "../../auth/session";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { playVoiceTone } from "./feedback";
import { useAnyVoiceAvailable, useLiveKitVoiceAvailable } from "./livekit";
import { useProposalRecipeTitles } from "./Proposals";
import {
  applyVoiceQtyDelta,
  blobToBase64,
  describeProposalOp,
  encodeWAV,
  floatToPCM16,
  frameRMS,
  initialVoiceChatState,
  parseVoiceWsEvent,
  pickVoiceMime,
  reduceVoiceChat,
  resampleLinear,
  sendFoodVoiceRequest,
  useVoiceOnline,
  VoiceSilenceTracker,
  voiceErrorText,
  VOICE_SAMPLE_RATE,
  type FoodVoiceBody,
  type FoodVoiceScreen,
  type FoodVoiceWsEvent,
  type VoiceChatTurn,
} from "./voice";
import { formatQtyTimes } from "./week";
import type { FoodProposal, FoodProposalOp } from "../../api/client";

/** Human label for an agent tool step; unknown tools stay unnamed jargon-free. */
const TOOL_STEP_LABELS: Record<string, string> = {
  food_propose: "Предлагаю изменения",
  food_plan_suggest: "Подбираю блюда",
  food_recipe_search: "Ищу рецепты",
  food_plan_regenerate_day: "Перестраиваю день",
  food_pantry_list: "Смотрю дом",
  food_shopping_list: "Смотрю покупки",
};

function toolStepLabel(name: string): string {
  return TOOL_STEP_LABELS[name] ?? "Шаг работы";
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
  /** A typed request from the calling screen («Что изменить?»): prefilled
   * into the draft and sent as the first turn as soon as the socket is up. */
  initialText?: string;
}

interface EditableOpState {
  op: FoodProposalOp;
  selected: boolean;
  removed: boolean;
}

const EDITABLE_QTY_OPS = new Set(["shop.add", "shop.set_qty", "pantry.upsert"]);

/**
 * Editable proposal card of the dialog: shop/home rows get a quantity
 * stepper (±) and a remove ×, everything else renders as a «было →
 * стало» line; every row (and memory) has a checkbox. Edits stay local;
 * accepting sends the chosen list over the socket and the server
 * validates it again before applying.
 */
function EditableProposalCard({
  spaceId,
  proposal,
  error,
  onAccept,
  onReject,
}: {
  spaceId: string;
  proposal: FoodProposal;
  error?: string;
  onAccept: (ops: FoodProposalOp[], memories: FoodProposal["memories"]) => Promise<void>;
  onReject: () => Promise<void>;
}) {
  const host = useHost();
  const titles = useProposalRecipeTitles(spaceId, proposal.ops);
  const [rows, setRows] = useState<EditableOpState[]>(() =>
    proposal.ops.map((op) => ({ op, selected: true, removed: false })),
  );
  const [keptMemories, setKeptMemories] = useState<boolean[]>(() => proposal.memories.map(() => true));
  const [busy, setBusy] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);

  const visibleRows = rows.map((row, index) => ({ ...row, index })).filter((row) => !row.removed);
  const selectedOps = visibleRows.filter((row) => row.selected).map((row) => row.op);
  const keptMemoryList = proposal.memories.filter((_, i) => keptMemories[i]);
  const canAcceptSelected = selectedOps.length > 0 || keptMemoryList.length > 0;

  function patchRow(index: number, patch: Partial<EditableOpState>) {
    setRows((prev) => prev.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  }

  function changeQty(index: number, sign: 1 | -1) {
    setRows((prev) =>
      prev.map((row, i) => {
        if (i !== index) {
          return row;
        }
        const qty = applyVoiceQtyDelta(row.op.qty ?? null, sign);
        return { ...row, op: { ...row.op, qty } };
      }),
    );
  }

  async function run(action: () => Promise<void>) {
    setLocalError(null);
    setBusy(true);
    try {
      await action();
      host.haptic("success");
      // The server confirms with proposal_resolved; the card unmounts.
    } catch (cause) {
      host.haptic("error");
      setLocalError(describeApiError(cause));
    } finally {
      setBusy(false);
    }
  }

  async function acceptAll() {
    await run(() => onAccept(visibleRows.map((row) => row.op), keptMemoryList));
  }

  async function acceptSelected() {
    await run(() => onAccept(selectedOps, keptMemoryList));
  }

  async function reject() {
    if (!(await host.showConfirm("Отклонить предложение? Ничего не изменится."))) {
      return;
    }
    await run(() => onReject());
  }

  const shownError = localError ?? error ?? null;

  return (
    <article className="card food-proposal food-voice__card" aria-label={`Предложение: ${proposal.explanation}`}>
      <p className="food-proposal__reply">{proposal.explanation}</p>
      {visibleRows.length > 0 && (
        <ul className="food-proposal__ops" aria-label="Изменения">
          {visibleRows.map((row) => {
            const { op, index } = row;
            const label = op.name ?? op.product_key ?? describeProposalOp(op, titles);
            if (EDITABLE_QTY_OPS.has(op.op)) {
              return (
                <li key={index} className="food-voice__card-row">
                  <Checkbox
                    checked={row.selected}
                    onCheckedChange={(checked) => patchRow(index, { selected: checked })}
                    aria-label={`Выбрать: ${label}`}
                  />
                  <span className="food-voice__card-name">{op.name ?? op.product_key ?? "позиция"}</span>
                  <span className="food-voice__stepper">
                    <button
                      type="button"
                      className="food-voice__step"
                      aria-label={`Уменьшить: ${label}`}
                      onClick={() => changeQty(index, -1)}
                    >
                      −
                    </button>
                    <span className="food-step__qty">{op.qty === null || op.qty === undefined ? "—" : formatQtyTimes(op.qty, op.unit ?? null)}</span>
                    <button
                      type="button"
                      className="food-voice__step"
                      aria-label={`Увеличить: ${label}`}
                      onClick={() => changeQty(index, 1)}
                    >
                      +
                    </button>
                  </span>
                  <button
                    type="button"
                    className="food-voice__remove"
                    aria-label={`Убрать: ${label}`}
                    onClick={() => patchRow(index, { removed: true })}
                  >
                    ×
                  </button>
                </li>
              );
            }
            return (
              <li key={index} className="food-voice__card-row">
                <Checkbox
                  checked={row.selected}
                  onCheckedChange={(checked) => patchRow(index, { selected: checked })}
                  aria-label={`Выбрать: ${describeProposalOp(op, titles)}`}
                />
                <span>{describeProposalOp(op, titles)}</span>
              </li>
            );
          })}
        </ul>
      )}

      {proposal.memories.length > 0 && (
        <fieldset className="food-proposal__memories">
          <legend className="cv-field__label">Запомню</legend>
          {proposal.memories.map((memory, index) => (
            <label key={index} className="food-check">
              <Checkbox
                checked={keptMemories[index] ?? true}
                onCheckedChange={(keep) => setKeptMemories((prev) => prev.map((v, i) => (i === index ? keep : v)))}
                aria-label={`Запомнить: ${memory.text}`}
              />
              <span>{memory.text}</span>
            </label>
          ))}
        </fieldset>
      )}

      {shownError && (
        <Notice tone="error" title="Не удалось">
          <span>{shownError}</span>
        </Notice>
      )}

      <div className="food-dialog__actions">
        <Button size="s" variant="primary" loading={busy} disabled={visibleRows.length === 0 && keptMemoryList.length === 0} onClick={() => void acceptAll()}>
          Принять всё
        </Button>
        <Button size="s" disabled={busy || !canAcceptSelected} onClick={() => void acceptSelected()}>
          Принять выбранное
        </Button>
        <Button size="s" variant="ghost" disabled={busy} onClick={() => void reject()}>
          Отклонить
        </Button>
      </div>
    </article>
  );
}

// The LiveKit sheet is loaded only when that mode actually opens, keeping the
// legacy dialog and the food shell chunks untouched.
const LiveKitVoiceSheetLazy = lazy(() =>
  import("./LiveKitVoiceSheet").then((module) => ({ default: module.LiveKitVoiceSheet })),
);

/**
 * Voice dialog sheet dispatcher: when the server exposes LiveKit voice
 * (`features.livekit_voice`) and the caller did not hand over an initial text
 * turn, it opens the LiveKit live voice sheet; otherwise it keeps the legacy
 * WebSocket dialog (text turns, transcript and proposal cards). The user can
 * always switch from LiveKit to the legacy dialog with «Текст и предложения».
 */
export function VoiceSheet(props: VoiceSheetProps) {
  const liveKit = useLiveKitVoiceAvailable();
  // A non-empty initialText is the legacy dialog's typed first turn.
  const [legacy, setLegacy] = useState(() => (props.initialText ?? "").trim() !== "");
  if (liveKit && !legacy) {
    return (
      <Suspense fallback={null}>
        <LiveKitVoiceSheetLazy
          workspaceId={props.workspaceId}
          screen={props.screen}
          week={props.week}
          autoStart={props.autoStart}
          onClose={props.onClose}
          onUseLegacy={() => setLegacy(true)}
        />
      </Suspense>
    );
  }
  // Switching from LiveKit is an explicit text/proposal fallback: do not grab
  // the microphone again on mount; the legacy dialog's mic button still works.
  return <LegacyVoiceSheet {...props} autoStart={liveKit ? false : props.autoStart} />;
}

/**
 * Legacy WebSocket voice dialog. Closed mid-flight, it stops the capture and
 * closes the socket (the server drops the conversation).
 */
function LegacyVoiceSheet({ workspaceId, screen, week, currentUserId, onClose, autoStart = false, initialText = "" }: VoiceSheetProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<VoicePhase>(() => (voiceCaptureSupported() ? { name: "idle" } : { name: "edit" }));
  const [elapsed, setElapsed] = useState(0);
  const [draft, setDraft] = useState(initialText);
  const [failure, setFailure] = useState<string | null>(null);
  const [level, setLevel] = useState(0);
  const [mime] = useState<string | null>(() => pickVoiceMime());
  const [chat, dispatch] = useReducer(reduceVoiceChat, undefined, initialVoiceChatState);

  const phaseRef = useRef(phase);
  phaseRef.current = phase;
  const chatRef = useRef(chat);
  chatRef.current = chat;

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const ctxRef = useRef<AudioContext | null>(null);
  const processorRef = useRef<ScriptProcessorNode | null>(null);
  const sourceRef = useRef<MediaStreamAudioSourceNode | null>(null);
  const analyserRef = useRef<AnalyserNode | null>(null);
  const pcmChunksRef = useRef<Uint8Array[]>([]);
  const pendingRef = useRef<Uint8Array[]>([]);
  const pendingBytesRef = useRef(0);
  const recordingRef = useRef(false);
  const silenceTrackerRef = useRef(new VoiceSilenceTracker());
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const mountedRef = useRef(true);
  const wsRef = useRef<WebSocket | null>(null);
  const wsReadyRef = useRef(false);
  const pendingInitialTextRef = useRef(initialText.trim());
  const wsFailedRef = useRef(false);
  const wsSentStartRef = useRef(false);
  const intentionalCloseRef = useRef(false);
  const fallbackUsedRef = useRef(false);
  const levelRef = useRef(0);
  const threadRef = useRef<HTMLDivElement | null>(null);
  const acceptWaitersRef = useRef(new Map<string, (ok: boolean) => void>());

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

  // --- WebSocket dialog ----------------------------------------------------

  function wsSend(value: unknown): boolean {
    const ws = wsRef.current;
    if (!ws || !wsReadyRef.current) {
      return false;
    }
    try {
      ws.send(JSON.stringify(value));
      return true;
    } catch {
      return false;
    }
  }

  /** Sends queued PCM (≥ ~250 ms batches, or everything when forced). */
  function flushPendingWs(force: boolean) {
    const ws = wsRef.current;
    if (!ws || !wsReadyRef.current || pendingBytesRef.current === 0) {
      return;
    }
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
      ws.send(bytes.buffer);
    } catch {
      wsFailedRef.current = true;
    }
  }

  function handleWsEvent(event: FoodVoiceWsEvent) {
    if (!mountedRef.current) {
      return;
    }
    dispatch(event);
    switch (event.type) {
      case "RUN_STARTED":
        setFailure(null);
        setPhase({ name: "working" });
        break;
      case "TEXT_MESSAGE_CONTENT":
        setPhase((prev) => (prev.name === "working" ? prev : { name: "working" }));
        break;
      case "RUN_FINISHED":
        setPhase((prev) => (prev.name === "record" ? prev : { name: "idle" }));
        break;
      case "RUN_ERROR": {
        if (event.code === "canceled") {
          setPhase({ name: "idle" });
          break;
        }
        const current = chatRef.current;
        const editable = current.live?.userText || current.livePartial || "";
        if (editable.trim() !== "") {
          setDraft(editable);
        }
        host.haptic("error");
        setFailure(voiceErrorText(event.code ?? null, event.message));
        setPhase({ name: "error" });
        break;
      }
      case "CUSTOM": {
        if (event.name === "ping") {
          // Server heartbeat: the answer keeps the dialog alive.
          wsSend({ type: "pong" });
        } else if (event.name === "proposal_resolved" || event.name === "proposal_error") {
          const value = event.value as { proposal_id?: unknown } | null;
          const id = typeof value?.proposal_id === "string" ? value.proposal_id : "";
          const waiter = acceptWaitersRef.current.get(id);
          if (waiter) {
            acceptWaitersRef.current.delete(id);
            waiter(event.name === "proposal_resolved");
          }
        } else if (event.name === "proposal") {
          setPhase((prev) => (prev.name === "record" ? prev : { name: "working" }));
        }
        break;
      }
      default:
        break;
    }
  }

  function connectWs() {
    if (wsRef.current) {
      return;
    }
    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const query = new URLSearchParams({ screen, week });
    const url = `${proto}//${window.location.host}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/food/voice/ws?${query.toString()}`;
    let ws: WebSocket;
    try {
      const token = getSessionToken();
      ws = token ? new WebSocket(url, token) : new WebSocket(url);
    } catch {
      wsFailedRef.current = true;
      return;
    }
    wsRef.current = ws;
    ws.onopen = () => {
      if (!mountedRef.current) {
        return;
      }
      wsReadyRef.current = true;
      wsFailedRef.current = false;
      wsSend({ type: "hello" });
      if (recordingRef.current && !wsSentStartRef.current) {
        wsSentStartRef.current = wsSend({ type: "start" });
      }
      flushPendingWs(true);
      // The «Что изменить?» field of the week screen hands its text over:
      // send it as the first turn of this dialog right away.
      const initial = pendingInitialTextRef.current;
      if (initial !== "") {
        pendingInitialTextRef.current = "";
        setDraft("");
        setFailure(null);
        if (wsSend({ type: "text", text: initial })) {
          setPhase({ name: "working" });
        }
      }
    };
    ws.onmessage = (message: MessageEvent) => {
      if (typeof message.data !== "string") {
        return;
      }
      const event = parseVoiceWsEvent(message.data);
      if (event) {
        handleWsEvent(event);
      }
    };
    ws.onerror = () => {
      wsReadyRef.current = false;
      wsFailedRef.current = true;
    };
    ws.onclose = () => {
      wsReadyRef.current = false;
      wsFailedRef.current = true;
      wsSentStartRef.current = false;
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      if (intentionalCloseRef.current || !mountedRef.current) {
        return;
      }
      if (phaseRef.current.name === "working") {
        host.haptic("error");
        setFailure("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
        setPhase({ name: "error" });
      }
    };
  }

  async function waitForWsOpen(timeoutMs = 3000): Promise<boolean> {
    if (wsReadyRef.current) {
      return true;
    }
    connectWs();
    const started = Date.now();
    while (Date.now() - started < timeoutMs) {
      if (wsReadyRef.current) {
        return true;
      }
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    return wsReadyRef.current;
  }

  /** Accept/reject a card over the socket; resolves when the server answers. */
  async function wsResolveProposal(proposalId: string, control: Record<string, unknown>): Promise<void> {
    if (!(await waitForWsOpen()) || !wsRef.current) {
      throw new Error("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
    }
    const answered = new Promise<boolean>((resolve) => {
      acceptWaitersRef.current.set(proposalId, resolve);
    });
    if (!wsSend({ ...control, proposal_id: proposalId })) {
      acceptWaitersRef.current.delete(proposalId);
      throw new Error("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
    }
    const ok = await Promise.race([
      answered,
      new Promise<boolean>((resolve) => setTimeout(() => resolve(false), 15_000)),
    ]);
    acceptWaitersRef.current.delete(proposalId);
    if (!ok) {
      throw new Error(chatRef.current.proposalErrors[proposalId] ?? "Не удалось обработать предложение.");
    }
  }

  // --- one-shot fallback -----------------------------------------------------

  /** One-shot fallback: the captured PCM (or text) through `/food/voice`. */
  async function sendOneShot(body: FoodVoiceBody) {
    abortRef.current?.abort();
    const aborter = new AbortController();
    abortRef.current = aborter;
    setFailure(null);
    setPhase({ name: "working" });
    let transcript = "";
    let reply = "";
    let proposal: FoodProposal | null = null;
    let errorCode: string | null = null;
    try {
      await sendFoodVoiceRequest({
        spaceId: workspaceId,
        body,
        signal: aborter.signal,
        onEvent: (event) => {
          if (event.kind === "transcript") {
            transcript = event.text;
          } else if (event.kind === "reply") {
            reply = event.text;
          } else if (event.kind === "proposal") {
            proposal = event.proposal;
            if (event.proposal.transcript) {
              transcript = event.proposal.transcript;
            }
          } else if (event.kind === "error") {
            errorCode = event.code;
          }
        },
      });
    } catch (cause) {
      if (!mountedRef.current || aborter.signal.aborted) {
        return;
      }
      host.haptic("error");
      setFailure(describeApiError(cause));
      setPhase({ name: "error" });
      return;
    }
    if (!mountedRef.current || aborter.signal.aborted) {
      return;
    }
    dispatch({ type: "RUN_STARTED" });
    if (transcript) {
      dispatch({ type: "CUSTOM", name: "transcript_final", value: { text: transcript } });
    }
    if (reply) {
      dispatch({ type: "TEXT_MESSAGE_START", messageId: "fallback" });
      dispatch({ type: "TEXT_MESSAGE_CONTENT", messageId: "fallback", delta: reply });
      dispatch({ type: "TEXT_MESSAGE_END", messageId: "fallback" });
    }
    if (proposal) {
      dispatch({ type: "CUSTOM", name: "proposal", value: proposal });
    }
    if (errorCode) {
      dispatch({ type: "RUN_ERROR", message: voiceErrorText(errorCode), code: errorCode });
      setDraft(transcript);
      setFailure(voiceErrorText(errorCode));
      setPhase({ name: "error" });
      return;
    }
    dispatch({ type: "RUN_FINISHED" });
    setPhase({ name: "idle" });
  }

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
          void sendOneShot({ audio_base64, mime: "audio/wav", screen, week });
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

  // --- capture ---------------------------------------------------------------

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
    wsSentStartRef.current = false;
    const source = ctx.createMediaStreamSource(stream);
    const processor = ctx.createScriptProcessor(4096, 1, 1);
    sourceRef.current = source;
    processorRef.current = processor;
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
    if (wsReadyRef.current) {
      wsSentStartRef.current = wsSend({ type: "start" });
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
      if (wsReadyRef.current) {
        flushPendingWs(false);
      }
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
          void sendOneShot({ audio_base64, mime: mime ?? "audio/webm", screen, week });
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
    mountedRef.current = true;
    connectWs();
    return () => {
      mountedRef.current = false;
      intentionalCloseRef.current = true;
      stopTimer();
      try {
        recorderRef.current?.stop();
      } catch {
        // Already stopped.
      }
      recorderRef.current = null;
      stopWebAudioGraph();
      abortRef.current?.abort();
      try {
        wsRef.current?.close();
      } catch {
        // Already closed.
      }
      wsRef.current = null;
      stopTracks();
    };
    // Runs once on open: later controls drive the dialog.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!autoStart || autoStartedRef.current) {
      return;
    }
    if (!online || !voiceCaptureSupported() || phase.name !== "idle") {
      return;
    }
    autoStartedRef.current = true;
    void startRecording();
    // Runs once on open.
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
      if (wsReadyRef.current && wsSentStartRef.current) {
        flushPendingWs(true);
        wsSend({ type: "stop" });
        wsSentStartRef.current = false;
        setPhase({ name: "working" });
      } else {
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

  /** Interrupt while the agent works: ask the server to cancel the turn
   * (or abort the one-shot fallback); arrived bubbles stay in the thread. */
  function interruptWork() {
    if (wsReadyRef.current) {
      wsSend({ type: "cancel" });
    }
    abortRef.current?.abort();
    setFailure(null);
    setPhase({ name: "idle" });
    dispatch({ type: "RUN_ERROR", message: "Отменено.", code: "canceled" });
  }

  function sendTextTurn(text: string) {
    const trimmed = text.trim();
    if (trimmed === "") {
      return;
    }
    setDraft("");
    setFailure(null);
    if (wsReadyRef.current && wsSend({ type: "text", text: trimmed })) {
      setPhase({ name: "working" });
      return;
    }
    void sendOneShot({ text: trimmed, screen, week });
  }

  // --- rendering -------------------------------------------------------------

  const liveAssistant = chat.live?.assistantText ?? "";
  const orbState =
    phase.name === "record" ? "listening" : phase.name === "working" ? (liveAssistant ? "answering" : "thinking") : "idle";
  const orbLabel =
    orbState === "listening" ? "Слушаю…" : orbState === "thinking" ? "Думаю…" : orbState === "answering" ? "Отвечаю…" : "Нажмите микрофон и говорите";
  const liveUserText = chat.livePartial || chat.live?.userText || "";
  const micDisabled = (phase.name === "idle" || phase.name === "edit" || phase.name === "error") && !online;

  useEffect(() => {
    const node = threadRef.current;
    if (node) {
      node.scrollTop = node.scrollHeight;
    }
  }, [chat, phase]);

  function renderUserBubble(text: string, live: boolean) {
    return (
      <p
        aria-live={live ? "polite" : undefined}
        className={`food-voice__bubble food-voice__bubble--user${live && phase.name === "record" ? " food-voice__bubble--live" : ""}`}
      >
        {text}
      </p>
    );
  }

  function renderTurn(turn: VoiceChatTurn, live: boolean) {
    const userText = live ? liveUserText || turn.userText : turn.userText;
    return (
      <div key={turn.id} className="food-voice__turn">
        {userText && renderUserBubble(userText, live)}
        {turn.reasoning && (
          <details className="food-voice__reasoning">
            <summary>Размышления</summary>
            <p>{turn.reasoning}</p>
          </details>
        )}
        {turn.tools.length > 0 && (
          <ul className="food-voice__feed" aria-label="Ход работы агента">
            {turn.tools.map((tool) => (
              <li key={tool.id} className="food-voice__feed-tool">
                {toolStepLabel(tool.name)} {tool.done ? "✓" : "…"}
              </li>
            ))}
          </ul>
        )}
        {turn.assistantText && (
          <p aria-live="polite" className="food-voice__bubble food-voice__bubble--assistant">
            {turn.assistantText}
          </p>
        )}
        {turn.proposals
          .filter((proposal) => !chat.resolvedProposalIds.includes(proposal.id))
          .map((proposal) => (
            <EditableProposalCard
              key={proposal.id}
              spaceId={workspaceId}
              proposal={proposal}
              error={chat.proposalErrors[proposal.id] ?? null}
              onAccept={async (ops, memories) => {
                await wsResolveProposal(proposal.id, { type: "accept", ops, memories });
              }}
              onReject={async () => {
                await wsResolveProposal(proposal.id, { type: "reject" });
              }}
            />
          ))}
      </div>
    );
  }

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
          {chat.turns.map((turn) => renderTurn(turn, false))}
          {chat.live && renderTurn(chat.live, true)}
          {!chat.live && chat.livePartial && renderTurn({ id: -1, userText: chat.livePartial, assistantText: "", reasoning: "", tools: [], proposals: [] }, true)}
        </div>

        {phase.name === "error" && (
          <div className="food-voice__error">
            <Notice tone="error" title="Голос не сработал">
              <span>{failure ?? "Попробуйте ещё раз."}</span>
            </Notice>
            <span className="food-dialog__actions">
              {(chat.live?.userText || chat.livePartial || draft) && (
                <Button
                  onClick={() => {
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

        {phase.name === "edit" ? (
          <div className="food-voice__text-editor">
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
                disabled={draft.trim() === "" || !online}
                onClick={() => {
                  setPhase({ name: "idle" });
                  sendTextTurn(draft);
                }}
              >
                Отправить
              </Button>
              <Button
                onClick={() => {
                  setDraft("");
                  setPhase({ name: "idle" });
                }}
              >
                Отмена
              </Button>
            </span>
          </div>
        ) : (
          <form
            className="food-voice__textform"
            onSubmit={(event) => {
              event.preventDefault();
              sendTextTurn(draft);
            }}
          >
            <input
              className="cv-input food-voice__textinput"
              value={draft}
              maxLength={1000}
              placeholder="Напишите сообщение…"
              aria-label="Текст просьбы"
              disabled={phase.name === "record" || phase.name === "working"}
              onChange={(event) => setDraft(event.target.value)}
            />
            <Button variant="primary" type="submit" disabled={draft.trim() === "" || !online || phase.name === "working"}>
              Отправить
            </Button>
          </form>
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
        </div>
        {!online && phase.name !== "record" && phase.name !== "working" && <p className="page__state">Нужна сеть.</p>}
        {currentUserId === null && null}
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
 * Mic button of one food screen. Hidden without `features.food_voice` or
 * `features.livekit_voice`; disabled offline with a «нужна сеть» note.
 */
export function VoiceMic({ workspaceId, screen, week, variant = "inline", hidden = false }: VoiceMicProps) {
  const available = useAnyVoiceAvailable();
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
