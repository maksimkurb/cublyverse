// LiveKit voice dialog sheet (DESIGN §7): the browser joins one LiveKit room,
// publishes the microphone and receives the agent's audio. The live dialog
// protocol (partial/final user transcripts, streamed assistant text and
// reasoning, tool steps and proposal cards) travels over LiveKit data channels
// on the same connection; the worker bridges turns to the Cublyverse backend.
// There is no voice WebSocket and no one-shot audio upload any more.

import { useEffect, useReducer, useRef, useState } from "react";
import { CardBoundary } from "../../assistant/cards/CardBoundary";
import { setQueryParam, useQueryParam } from "../../router/router";
import { useQueryClient } from "@tanstack/react-query";
import type { Room, RemoteTrack } from "livekit-client";

import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { playVoiceTone } from "./feedback";
import {
  liveKitErrorText,
  liveKitSupported,
  loadLiveKitClient,
  requestLiveKitSession,
  useAnyVoiceAvailable,
} from "./livekit";
import { useProposalRecipeTitles } from "./Proposals";
import {
  applyVoiceQtyDelta,
  describeProposalOp,
  initialVoiceChatState,
  parseVoiceWsEvent,
  reduceVoiceChat,
  useVoiceOnline,
  voiceErrorText,
  VOICE_CLIENT_TOPIC,
  VOICE_SERVER_TOPIC,
  type VoiceScreen,
  type FoodVoiceWsEvent,
  type VoiceChatTurn,
} from "./voice";
import { formatQtyTimes } from "./week";
import type { FoodProposal, FoodProposalOp } from "../../api/client";
import { AssistantSheet } from "../../assistant/AssistantSheet";
import { newThreadId } from "../../assistant/agent";

/** Human label for an agent tool step; unknown tools stay unnamed jargon-free. */
const TOOL_STEP_LABELS: Record<string, string> = {
  food_propose: "Предлагаю изменения",
  food_plan_suggest: "Подбираю блюда",
  food_recipe_search: "Ищу рецепты",
  food_plan_regenerate_day: "Перестраиваю день",
  food_pantry_list: "Смотрю дом",
  food_pantry_update: "Обновляю продукты",
  food_shopping_list: "Смотрю покупки",
  reminders_list: "Смотрю напоминания",
  reminders_get: "Смотрю напоминание",
  reminders_create: "Создаю напоминание",
  reminders_update: "Меняю напоминание",
  reminders_delete: "Удаляю напоминание",
  reminders_complete: "Отмечаю выполненным",
  craft_reference: "Смотрю справочники",
  craft_catalog_search: "Ищу в каталоге",
  craft_inventory_list: "Смотрю запасы",
  craft_stock_adjust: "Меняю остаток",
  craft_stock_set: "Ставлю остаток",
  craft_stock_remove: "Убираю из запасов",
  craft_item_create: "Создаю материал",
  craft_item_update: "Меняю материал",
  craft_item_delete: "Удаляю материал",
  craft_item_link: "Связываю материал",
  craft_wishlist_list: "Смотрю список желаний",
  craft_wishlist_add: "Добавляю в желания",
  craft_wishlist_update: "Меняю желание",
  craft_wishlist_remove: "Убираю из желаний",
  craft_wishlist_mark_bought: "Отмечаю купленным",
  craft_project_list: "Смотрю проекты",
  craft_project_get: "Смотрю проект",
  craft_project_create: "Создаю проект",
  craft_project_set_material: "Добавляю материал в проект",
  craft_project_use_material: "Списаю материал из проекта",
  craft_project_shortage_to_wishlist: "Добавляю нехватку в желания",
  spaces_list: "Смотрю пространства",
  whoami: "Смотрю профиль",
  profile_get: "Смотрю профиль",
  profile_tokens_list: "Смотрю токены",
  profile_token_create: "Создаю токен",
  profile_token_revoke: "Отзываю токен",
  profile_update_delivery: "Меняю доставку",
};

function toolStepLabel(name: string): string {
  return TOOL_STEP_LABELS[name] ?? "Шаг работы";
}

function formatElapsed(totalSeconds: number): string {
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}:${String(seconds).padStart(2, "0")}`;
}

function hasMicrophone(): boolean {
  return (
    typeof navigator !== "undefined" &&
    navigator.mediaDevices !== undefined &&
    typeof navigator.mediaDevices.getUserMedia === "function"
  );
}

type ConnectionPhase = "idle" | "connecting" | "connected" | "error" | "unsupported";

export interface VoiceSheetProps {
  workspaceId: string;
  screen: VoiceScreen;
  week: string;
  currentUserId: string | null;
  onClose: () => void;
  /** Enables the microphone as soon as the room connects (the mic button flow). */
  autoStart?: boolean;
  /** A typed request from the calling screen («Что изменить?»): sent as the
   * first turn as soon as the room is connected. */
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
 * accepting sends the chosen list over the data channel and the server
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

interface AttachedAudio {
  track: RemoteTrack;
  element: HTMLAudioElement;
}

interface ResolveWaiter {
  resolve: (result: { ok: boolean; message?: string }) => void;
}

/**
 * LiveKit voice dialog: one room carries the microphone, the agent audio and
 * the live chat/proposal events. The transcript, assistant text, reasoning
 * and proposal cards are all rendered in the same thread as typed requests.
 */
export function VoiceSheet({
  workspaceId,
  screen,
  week,
  currentUserId,
  onClose,
  autoStart = false,
  initialText = "",
}: VoiceSheetProps) {
  const host = useHost();
  const queryClient = useQueryClient();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<ConnectionPhase>("idle");
  const [micOn, setMicOn] = useState(false);
  const [agentSpeaking, setAgentSpeaking] = useState(false);
  const [audioBlocked, setAudioBlocked] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [micError, setMicError] = useState<string | null>(null);
  const [turnError, setTurnError] = useState<string | null>(null);
  const [elapsed, setElapsed] = useState(0);
  const [draft, setDraft] = useState("");
  const [chat, dispatch] = useReducer(reduceVoiceChat, undefined, initialVoiceChatState);

  const mountedRef = useRef(true);
  const intentionalCloseRef = useRef(false);
  const roomRef = useRef<Room | null>(null);
  const audioHostRef = useRef<HTMLDivElement | null>(null);
  const attachmentsRef = useRef<AttachedAudio[]>([]);
  const startingRef = useRef(false);
  const initialStartedRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const chatRef = useRef(chat);
  chatRef.current = chat;
  const phaseRef = useRef(phase);
  phaseRef.current = phase;
  const micOnRef = useRef(micOn);
  micOnRef.current = micOn;
  const initialTextRef = useRef(initialText.trim());
  const threadRef = useRef<HTMLDivElement | null>(null);
  const waitersRef = useRef(new Map<string, ResolveWaiter>());
  const workerReadyRef = useRef(false);
  const pendingClientRef = useRef<Array<Record<string, unknown>>>([]);

  function stopTimer() {
    if (timerRef.current !== null) {
      clearInterval(timerRef.current);
      timerRef.current = null;
    }
  }

  function startTimer() {
    stopTimer();
    timerRef.current = setInterval(() => {
      setElapsed((prev) => prev + 1);
    }, 1000);
  }

  function removeAudioElements() {
    for (const { element } of attachmentsRef.current) {
      try {
        element.pause();
      } catch {
        // Already stopped.
      }
      element.remove();
    }
    attachmentsRef.current = [];
  }

  function cleanupRoom() {
    stopTimer();
    abortRef.current?.abort();
    abortRef.current = null;
    const room = roomRef.current;
    roomRef.current = null;
    removeAudioElements();
    if (room) {
      try {
        void Promise.resolve(room.localParticipant.setMicrophoneEnabled(false)).catch(() => undefined);
      } catch {
        // Room already gone.
      }
      try {
        room.localParticipant.trackPublications.forEach((publication) => {
          const track = publication.track as { mediaStreamTrack?: MediaStreamTrack } | undefined;
          try {
            track?.mediaStreamTrack?.stop();
          } catch {
            // Already stopped.
          }
        });
      } catch {
        // Mock/older room object.
      }
      try {
        void Promise.resolve(room.disconnect()).catch(() => undefined);
      } catch {
        // Already disconnected.
      }
    }
    workerReadyRef.current = false;
    pendingClientRef.current = [];
    if (mountedRef.current) {
      setMicOn(false);
      setAgentSpeaking(false);
      setAudioBlocked(false);
    }
  }

  async function tryStartAudio(room: Room) {
    try {
      await room.startAudio();
      if (mountedRef.current) {
        setAudioBlocked(false);
      }
    } catch {
      if (mountedRef.current) {
        setAudioBlocked(true);
      }
    }
  }

  async function publishRawClient(payload: Record<string, unknown>): Promise<boolean> {
    const room = roomRef.current;
    const participant = room?.localParticipant as
      | { publishData?: (data: Uint8Array, options?: { reliable?: boolean; topic?: string }) => Promise<void> | void }
      | undefined;
    if (!participant || typeof participant.publishData !== "function") {
      return false;
    }
    try {
      const bytes = new TextEncoder().encode(JSON.stringify(payload));
      await Promise.resolve(participant.publishData(bytes, { reliable: true, topic: VOICE_CLIENT_TOPIC }));
      return true;
    } catch {
      return false;
    }
  }

  function roomHasAgent(room: Room | null): boolean {
    if (!room) {
      return false;
    }
    try {
      const participants = (room as unknown as { remoteParticipants?: Map<string, { isAgent?: boolean }> }).remoteParticipants;
      if (!participants) {
        return false;
      }
      return Array.from(participants.values()).some((participant) => Boolean(participant?.isAgent));
    } catch {
      return false;
    }
  }

  async function flushPendingClient() {
    if (!workerReadyRef.current) {
      return;
    }
    const queued = pendingClientRef.current;
    pendingClientRef.current = [];
    for (const payload of queued) {
      const sent = await publishRawClient(payload);
      if (!sent) {
        pendingClientRef.current.unshift(payload);
        break;
      }
    }
  }

  function markWorkerReady() {
    if (workerReadyRef.current) {
      return;
    }
    workerReadyRef.current = true;
    void flushPendingClient();
  }

  async function publishClient(payload: Record<string, unknown>): Promise<boolean> {
    if (!workerReadyRef.current) {
      // The browser joins the LiveKit room slightly before the dispatched
      // worker does: data packets are not stored, so hold the first turns
      // (notably «Что изменить?»'s initialText) until the agent participant
      // is visible in the room.
      pendingClientRef.current.push(payload);
      return true;
    }
    return publishRawClient(payload);
  }

  function resolveWaiter(proposalId: string, result: { ok: boolean; message?: string }) {
    const waiter = waitersRef.current.get(proposalId);
    if (waiter) {
      waitersRef.current.delete(proposalId);
      waiter.resolve(result);
    }
  }

  function handleServerEvent(event: FoodVoiceWsEvent) {
    if (!mountedRef.current) {
      return;
    }
    if (event.type === "RUN_ERROR" && event.code !== "canceled") {
      const current = chatRef.current;
      const editable = current.live?.userText || current.livePartial || "";
      if (editable.trim() !== "") {
        setDraft((prev) => (prev.trim() === "" ? editable : prev));
      }
    }
    dispatch(event);
    switch (event.type) {
      case "RUN_STARTED":
        setTurnError(null);
        break;
      case "RUN_ERROR":
        if (event.code === "canceled") {
          setTurnError(null);
        } else {
          host.haptic("error");
          setTurnError(voiceErrorText(event.code ?? null, event.message));
        }
        break;
      case "CUSTOM": {
        if (event.name === "proposal_resolved" || event.name === "proposal_error") {
          const value = event.value as { proposal_id?: unknown; message?: unknown } | null;
          const id = typeof value?.proposal_id === "string" ? value.proposal_id : "";
          if (id !== "") {
            resolveWaiter(id, {
              ok: event.name === "proposal_resolved",
              message: typeof value?.message === "string" ? value.message : undefined,
            });
          }
        }
        break;
      }
      default:
        break;
    }
  }

  async function enableMic(room: Room): Promise<boolean> {
    if (!hasMicrophone()) {
      setMicError("Микрофон недоступен в этом браузере.");
      setMicOn(false);
      return false;
    }
    try {
      await room.localParticipant.setMicrophoneEnabled(true, {
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true,
      });
      if (!mountedRef.current) {
        return false;
      }
      setMicOn(true);
      setMicError(null);
      host.haptic("selection");
      playVoiceTone("start");
      return true;
    } catch (cause) {
      if (!mountedRef.current) {
        return false;
      }
      host.haptic("error");
      setMicOn(false);
      setMicError(liveKitErrorText(cause));
      return false;
    }
  }

  async function start(enableMicrophone: boolean) {
    if (startingRef.current) {
      return;
    }
    if (!liveKitSupported()) {
      cleanupRoom();
      setFailure(
        host.isTelegram
          ? "В Telegram на компьютере встроенный браузер отключает микрофон и WebRTC, поэтому голосовой разговор здесь недоступен. Откройте приложение в Firefox или Chrome — там голос работает."
          : "Этот браузер не поддерживает микрофон и WebRTC, поэтому голосовой разговор недоступен. Откройте приложение в Firefox или Chrome.",
      );
      setPhase("unsupported");
      return;
    }
    if (!online) {
      if (mountedRef.current) {
        setPhase("error");
        setFailure("Нужна сеть. Проверьте подключение и попробуйте снова.");
      }
      return;
    }
    startingRef.current = true;
    cleanupRoom();
    const aborter = new AbortController();
    abortRef.current = aborter;
    intentionalCloseRef.current = false;
    setFailure(null);
    setMicError(null);
    setTurnError(null);
    setAudioBlocked(false);
    setElapsed(0);
    setPhase("connecting");
    try {
      const session = await requestLiveKitSession({
        spaceId: workspaceId,
        screen,
        week,
        signal: aborter.signal,
      });
      if (!mountedRef.current) {
        return;
      }
      const livekit = await loadLiveKitClient();
      if (!mountedRef.current) {
        return;
      }
      const room = new livekit.Room({ adaptiveStream: false, dynacast: false });
      roomRef.current = room;

      room.on(livekit.RoomEvent.TrackSubscribed, (track) => {
        if (track.kind !== livekit.Track.Kind.Audio) {
          return;
        }
        const element = track.attach() as HTMLAudioElement;
        element.autoplay = true;
        element.setAttribute("playsinline", "true");
        element.style.display = "none";
        audioHostRef.current?.appendChild(element);
        attachmentsRef.current.push({ track, element });
        const played = element.play?.();
        if (played && typeof played.catch === "function") {
          played.catch(() => {
            if (mountedRef.current) {
              setAudioBlocked(true);
            }
          });
        }
        void tryStartAudio(room);
      });
      room.on(livekit.RoomEvent.TrackUnsubscribed, (track) => {
        const keep: AttachedAudio[] = [];
        for (const attached of attachmentsRef.current) {
          if (attached.track === track) {
            try {
              attached.element.pause();
            } catch {
              // Already stopped.
            }
            attached.element.remove();
          } else {
            keep.push(attached);
          }
        }
        attachmentsRef.current = keep;
        try {
          track.detach().forEach((element) => element.remove());
        } catch {
          // Already detached.
        }
        if (mountedRef.current && attachmentsRef.current.length === 0) {
          setAgentSpeaking(false);
        }
      });
      room.on(livekit.RoomEvent.ActiveSpeakersChanged, (speakers) => {
        if (!mountedRef.current) {
          return;
        }
        const localIdentity = room.localParticipant.identity;
        setAgentSpeaking(speakers.some((participant) => participant.identity !== localIdentity));
      });
      room.on(
        livekit.RoomEvent.DataReceived,
        (payload: Uint8Array, _participant?: unknown, _kind?: unknown, topic?: string) => {
          if (topic && topic !== VOICE_SERVER_TOPIC) {
            return;
          }
          let text = "";
          try {
            text = new TextDecoder().decode(payload);
          } catch {
            return;
          }
          const event = parseVoiceWsEvent(text);
          if (event) {
            handleServerEvent(event);
          }
        },
      );
      room.on(livekit.RoomEvent.ParticipantConnected, (participant) => {
        if (participant.isAgent) {
          markWorkerReady();
        }
      });
      room.on(livekit.RoomEvent.Reconnecting, () => {
        if (mountedRef.current) {
          setPhase("connecting");
        }
      });
      room.on(livekit.RoomEvent.Reconnected, () => {
        if (mountedRef.current) {
          setPhase("connected");
        }
      });
      room.on(livekit.RoomEvent.AudioPlaybackStatusChanged, () => {
        if (mountedRef.current && typeof room.canPlaybackAudio === "boolean") {
          setAudioBlocked(!room.canPlaybackAudio);
        }
      });
      room.on(livekit.RoomEvent.Disconnected, () => {
        if (!mountedRef.current || intentionalCloseRef.current) {
          return;
        }
        cleanupRoom();
        host.haptic("error");
        setFailure("Связь с голосовым сервером прервалась. Попробуйте снова.");
        setPhase("error");
      });

      await room.connect(session.url, session.token);
      if (!mountedRef.current) {
        cleanupRoom();
        return;
      }
      if (roomHasAgent(room)) {
        markWorkerReady();
      }
      await tryStartAudio(room);
      if (!mountedRef.current) {
        cleanupRoom();
        return;
      }
      setPhase("connected");
      startTimer();
      const initial = initialTextRef.current;
      if (initial !== "") {
        initialTextRef.current = "";
        setDraft("");
        const sent = await publishClient({ type: "text", text: initial });
        if (!sent && mountedRef.current) {
          initialTextRef.current = initial;
          setTurnError("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
        }
      }
      if (enableMicrophone) {
        await enableMic(room);
      }
    } catch (cause) {
      if (!mountedRef.current) {
        return;
      }
      cleanupRoom();
      host.haptic("error");
      setFailure(liveKitErrorText(cause));
      setPhase("error");
    } finally {
      startingRef.current = false;
    }
  }

  async function toggleMic() {
    const room = roomRef.current;
    if (!room || phaseRef.current !== "connected") {
      return;
    }
    const next = !micOnRef.current;
    if (next) {
      await enableMic(room);
      return;
    }
    try {
      await room.localParticipant.setMicrophoneEnabled(false);
      if (!mountedRef.current) {
        return;
      }
      setMicOn(false);
      setMicError(null);
      host.haptic("selection");
      playVoiceTone("stop");
    } catch (cause) {
      if (!mountedRef.current) {
        return;
      }
      host.haptic("error");
      setMicError(liveKitErrorText(cause));
    }
  }

  async function unlockAudio() {
    const room = roomRef.current;
    if (!room) {
      return;
    }
    host.haptic("selection");
    await tryStartAudio(room);
  }

  function handleClose() {
    intentionalCloseRef.current = true;
    for (const waiter of waitersRef.current.values()) {
      waiter.resolve({ ok: false, message: "Диалог закрыт." });
    }
    waitersRef.current.clear();
    cleanupRoom();
    // Module tools may have changed reminders, stock or tokens while the
    // sheet was open; refresh the screen behind it when the dialog closes.
    void queryClient.invalidateQueries();
    onClose();
  }

  function sendTextTurn(text: string) {
    const trimmed = text.trim();
    if (trimmed === "") {
      return;
    }
    if (phaseRef.current !== "connected") {
      setTurnError("Голосовой диалог ещё не подключён. Попробуйте через секунду.");
      return;
    }
    setDraft("");
    setTurnError(null);
    void publishClient({ type: "text", text: trimmed }).then((sent) => {
      if (!sent && mountedRef.current) {
        setDraft(trimmed);
        setTurnError("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
      }
    });
  }

  function interruptWork() {
    void publishClient({ type: "cancel" });
    setTurnError(null);
    dispatch({ type: "RUN_ERROR", message: "Отменено.", code: "canceled" });
  }

  async function resolveProposal(proposalId: string, control: Record<string, unknown>): Promise<void> {
    if (phaseRef.current !== "connected") {
      throw new Error("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
    }
    const answered = new Promise<{ ok: boolean; message?: string }>((resolve) => {
      waitersRef.current.set(proposalId, { resolve });
    });
    const sent = await publishClient({ ...control, proposal_id: proposalId });
    if (!sent) {
      waitersRef.current.delete(proposalId);
      throw new Error("Нет связи с сервером. Проверьте сеть и попробуйте снова.");
    }
    const result = await Promise.race([
      answered,
      new Promise<{ ok: boolean; message?: string }>((resolve) =>
        setTimeout(() => resolve({ ok: false }), 15_000),
      ),
    ]);
    waitersRef.current.delete(proposalId);
    if (!result.ok) {
      throw new Error(
        result.message || chatRef.current.proposalErrors[proposalId] || "Не удалось обработать предложение.",
      );
    }
  }

  useEffect(() => {
    mountedRef.current = true;
    const waiters = waitersRef.current;
    return () => {
      mountedRef.current = false;
      intentionalCloseRef.current = true;
      for (const waiter of waiters.values()) {
        waiter.resolve({ ok: false, message: "Диалог закрыт." });
      }
      waiters.clear();
      cleanupRoom();
    };
    // Runs once on unmount: cleanup must never miss a late room.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (initialStartedRef.current || !online) {
      return;
    }
    initialStartedRef.current = true;
    void start(autoStart);
    // Starts once when the sheet opens online.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [online]);

  const assistantBusy = chat.live !== null && chat.livePartial === "";
  const orbState: "idle" | "listening" | "thinking" | "answering" =
    phase === "connecting"
      ? "thinking"
      : phase === "connected"
        ? chat.live
          ? chat.live.assistantText
            ? "answering"
            : "thinking"
          : agentSpeaking
            ? "answering"
            : micOn
              ? "listening"
              : "idle"
        : "idle";
  const statusLabel =
    phase === "idle"
      ? "Нажмите микрофон и говорите"
      : phase === "connecting"
        ? "Подключаюсь…"
        : phase === "connected"
          ? chat.live
            ? chat.live.assistantText
              ? "Отвечаю…"
              : "Думаю…"
            : agentSpeaking
              ? "Ассистент отвечает…"
              : micOn
                ? "Слушаю…"
                : "Микрофон выключен"
          : phase === "unsupported"
            ? "Голос недоступен"
            : "Голос не сработал";
  const micLabel =
    phase === "connecting"
      ? "Подключение…"
      : phase === "unsupported"
        ? "Голос недоступен"
        : phase === "error"
          ? "Начать разговор"
          : phase === "idle"
            ? "Начать разговор"
            : assistantBusy
              ? "Остановить"
              : micOn
                ? "Выключить микрофон"
                : "Включить микрофон";
  const actionDisabled =
    phase === "connecting" || phase === "unsupported" || (!online && phase !== "connected");

  const liveUserText = chat.livePartial || chat.live?.userText || "";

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
        className={`food-voice__bubble food-voice__bubble--user${live && chat.livePartial ? " food-voice__bubble--live" : ""}`}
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
            <CardBoundary key={proposal.id}>
              <EditableProposalCard
                spaceId={workspaceId}
                proposal={proposal}
                error={chat.proposalErrors[proposal.id] ?? null}
                onAccept={async (ops, memories) => {
                  await resolveProposal(proposal.id, { type: "accept", ops, memories });
                }}
                onReject={async () => {
                  await resolveProposal(proposal.id, { type: "reject" });
                }}
              />
            </CardBoundary>
          ))}
      </div>
    );
  }

  return (
    <Sheet title="Голосовой ввод" onClose={handleClose} className="cv-sheet--voice" swipeGuard="header">
      <div className="food-voice">
        <div className="food-voice__orb-area">
          <div
            aria-hidden="true"
            className={`food-voice__orb food-voice__orb--${orbState}`}
          >
            <span className="food-voice__orb-ring food-voice__orb-ring--1" />
            <span className="food-voice__orb-ring food-voice__orb-ring--2" />
          </div>
          <p className="food-voice__orb-label" role="status" aria-live="polite">
            {statusLabel}
          </p>
          {phase === "connected" && micOn && <p className="food-voice__timer">{formatElapsed(elapsed)}</p>}
        </div>

        <div ref={audioHostRef} className="food-voice__audio" hidden />

        {audioBlocked && phase === "connected" && (
          <Notice tone="info" title="Звук браузера">
            <span>Браузер заблокировал воспроизведение ответа. Нажмите, чтобы включить звук.</span>
            <Button size="s" onClick={() => void unlockAudio()}>
              Включить звук
            </Button>
          </Notice>
        )}

        <div className="food-voice__thread" ref={threadRef}>
          {chat.turns.map((turn) => renderTurn(turn, false))}
          {chat.live && renderTurn(chat.live, true)}
          {!chat.live && chat.livePartial && renderTurn({ id: -1, userText: chat.livePartial, assistantText: "", reasoning: "", tools: [], proposals: [] }, true)}
        </div>

        {phase === "unsupported" && (
          <div className="food-voice__error">
            <Notice tone="error" title="Голос в этом браузере недоступен">
              <span>
                {failure ??
                  "Этот браузер не поддерживает микрофон и WebRTC, поэтому голосовой разговор недоступен."}
              </span>
            </Notice>
            {host.isTelegram && (
              <span className="food-dialog__actions">
                <Button onClick={() => host.openExternal(window.location.href)}>
                  Открыть в браузере
                </Button>
              </span>
            )}
          </div>
        )}

        {phase === "error" && (
          <div className="food-voice__error">
            <Notice tone="error" title="Голос не сработал">
              <span>{failure ?? "Попробуйте ещё раз."}</span>
            </Notice>
            <span className="food-dialog__actions">
              <Button disabled={!online} onClick={() => void start(autoStart)}>
                Повторить
              </Button>
            </span>
          </div>
        )}

        {micError && (
          <Notice tone="error" title="Микрофон">
            <span>{micError}</span>
          </Notice>
        )}

        {turnError && (
          <div className="food-voice__error">
            <Notice tone="error" title="Не получилось">
              <span>{turnError}</span>
            </Notice>
          </div>
        )}

        {phase !== "unsupported" && (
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
              disabled={phase !== "connected"}
              onChange={(event) => setDraft(event.target.value)}
            />
            <Button
              variant="primary"
              type="submit"
              disabled={draft.trim() === "" || !online || phase !== "connected" || assistantBusy}
            >
              Отправить
            </Button>
          </form>
        )}

        {phase !== "unsupported" && (
          <div className="food-voice__controls">
            <button
              type="button"
              className={`food-voice__big-mic food-voice__big-mic--${orbState}`}
              aria-label={micLabel}
              disabled={actionDisabled}
              onClick={() => {
                if (phase === "connected") {
                  if (assistantBusy) {
                    interruptWork();
                  } else {
                    void toggleMic();
                  }
                } else if (phase !== "connecting") {
                  void start(phase === "idle" ? autoStart || !hasMicrophone() : autoStart);
                }
              }}
            >
              {phase === "connected" && assistantBusy ? (
                <span className="food-voice__stop-square" aria-hidden="true" />
              ) : (
                <IconMic size={28} aria-hidden="true" />
              )}
            </button>
          </div>
        )}
        {!online && phase !== "connected" && <p className="page__state">Нужна сеть.</p>}
        {currentUserId === null && null}
      </div>
    </Sheet>
  );
}

export interface VoiceMicProps {
  workspaceId: string;
  screen: VoiceScreen;
  week: string;
  /** `inline` is the text button of the other screens; `fab` is the round 56px floating button of the week cluster. */
  variant?: "inline" | "fab";
  /** FAB only: slides the button away (scrolling down) without unmounting the sheet. */
  hidden?: boolean;
}

/**
 * Mic button of one food screen. Hidden without `features.livekit_voice`;
 * disabled offline with a «нужна сеть» note.
 */
export function VoiceMic({ workspaceId, screen, week, variant = "inline", hidden = false }: VoiceMicProps) {
  const available = useAnyVoiceAvailable();
  const online = useVoiceOnline();
  // The tap opens the assistant chat and starts dictation. One thread id
  // keeps the server conversation across reopens.
  // The open chat is part of the address (`?assistant=voice` starts dictation,
  // `?assistant=chat` only opens), so it has a deep link and the back button
  // closes it.
  const mode = useQueryParam("assistant");
  const open = mode !== null;
  const pushed = useRef(false);
  const [threadId] = useState(() => newThreadId());
  function setOpen(next: boolean) {
    if (next) {
      pushed.current = true;
      setQueryParam("assistant", "voice");
    } else if (new URLSearchParams(window.location.search).get("assistant") === null) {
      // A card already navigated away: the sheet is gone with the address,
      // going back would undo that navigation.
      pushed.current = false;
    } else if (pushed.current) {
      pushed.current = false;
      window.history.back();
    } else {
      setQueryParam("assistant", null, true);
    }
  }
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
        <AssistantSheet
          context={{ screen, workspaceId, week }}
          threadId={threadId}
          onClose={() => setOpen(false)}
          autoDictate={mode === "voice"}
        />
      )}
    </>
  );
}
