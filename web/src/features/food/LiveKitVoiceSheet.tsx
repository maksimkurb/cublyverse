// LiveKit live voice sheet of the «Покушать» module (DESIGN §7): the backend
// mints a short-lived room token, the browser publishes its microphone and
// plays the voice agent's remote audio. The legacy WebSocket dialog with
// text/proposal cards stays reachable through «Текст и предложения».

import { useEffect, useRef, useState } from "react";
import type { Room, RemoteTrack } from "livekit-client";

import { useHost } from "../../host/HostContext";
import { Button, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { playVoiceTone } from "./feedback";
import {
  liveKitErrorText,
  loadLiveKitClient,
  requestLiveKitSession,
} from "./livekit";
import { useVoiceOnline, type FoodVoiceScreen } from "./voice";

type LiveKitPhase = "idle" | "connecting" | "connected" | "error";

interface AttachedAudio {
  track: RemoteTrack;
  element: HTMLAudioElement;
}

export interface LiveKitVoiceSheetProps {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  onClose: () => void;
  /** Connect and enable the microphone as soon as the sheet opens. */
  autoStart?: boolean;
  /** Switches to the legacy WebSocket dialog (text and proposal cards). */
  onUseLegacy?: () => void;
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

/**
 * Live voice dialog over LiveKit. Closing the sheet stops the microphone,
 * detaches every remote audio element and disconnects the room.
 */
export function LiveKitVoiceSheet({
  workspaceId,
  screen,
  week,
  onClose,
  autoStart = false,
  onUseLegacy,
}: LiveKitVoiceSheetProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<LiveKitPhase>("idle");
  const [micOn, setMicOn] = useState(false);
  const [agentSpeaking, setAgentSpeaking] = useState(false);
  const [audioBlocked, setAudioBlocked] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [elapsed, setElapsed] = useState(0);

  const mountedRef = useRef(true);
  const intentionalCloseRef = useRef(false);
  const roomRef = useRef<Room | null>(null);
  const audioHostRef = useRef<HTMLDivElement | null>(null);
  const attachmentsRef = useRef<AttachedAudio[]>([]);
  const startingRef = useRef(false);
  const autoStartedRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);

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

  async function start() {
    if (startingRef.current) {
      return;
    }
    if (!online) {
      host.haptic("error");
      setFailure("Нужна сеть. Проверьте подключение и попробуйте снова.");
      setPhase("error");
      return;
    }
    if (!hasMicrophone()) {
      host.haptic("error");
      setFailure("Микрофон недоступен в этом браузере.");
      setPhase("error");
      return;
    }
    startingRef.current = true;
    cleanupRoom();
    const aborter = new AbortController();
    abortRef.current = aborter;
    intentionalCloseRef.current = false;
    setFailure(null);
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
      await tryStartAudio(room);
      await room.localParticipant.setMicrophoneEnabled(true);
      if (!mountedRef.current) {
        cleanupRoom();
        return;
      }
      setPhase("connected");
      setMicOn(true);
      host.haptic("selection");
      playVoiceTone("start");
      startTimer();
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
    if (!room || phase !== "connected") {
      return;
    }
    const next = !micOn;
    try {
      await room.localParticipant.setMicrophoneEnabled(next);
      if (!mountedRef.current) {
        return;
      }
      setMicOn(next);
      setFailure(null);
      host.haptic("selection");
      playVoiceTone(next ? "start" : "stop");
    } catch (cause) {
      if (!mountedRef.current) {
        return;
      }
      host.haptic("error");
      setFailure(liveKitErrorText(cause));
      if (next) {
        setMicOn(false);
      }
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
    cleanupRoom();
    onClose();
  }

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      intentionalCloseRef.current = true;
      cleanupRoom();
    };
    // Runs once on unmount: cleanup must never miss a late room.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!autoStart || autoStartedRef.current) {
      return;
    }
    if (!online) {
      return;
    }
    autoStartedRef.current = true;
    void start();
    // Starts once on open (or when the network returns).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoStart, online]);

  const orbState =
    phase === "connecting"
      ? "thinking"
      : phase === "connected"
        ? agentSpeaking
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
          ? agentSpeaking
            ? "Ассистент отвечает…"
            : micOn
              ? "Слушаю…"
              : "Микрофон выключен"
          : "Голос не сработал";
  const micLabel =
    phase === "idle"
      ? "Начать разговор"
      : phase === "connecting"
        ? "Подключение…"
        : phase === "connected"
          ? micOn
            ? "Выключить микрофон"
            : "Включить микрофон"
          : "Повторить";
  const actionDisabled = phase === "connecting" || (!online && phase !== "connected");

  return (
    <Sheet title="Голосовой ввод" onClose={handleClose} className="cv-sheet--voice">
      <div className="food-voice">
        <div className="food-voice__orb-area">
          <div aria-hidden="true" className={`food-voice__orb food-voice__orb--${orbState}`}>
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

        {phase === "error" && (
          <div className="food-voice__error">
            <Notice tone="error" title="Голос не сработал">
              <span>{failure ?? "Попробуйте ещё раз."}</span>
            </Notice>
            <span className="food-dialog__actions">
              <Button disabled={!online} onClick={() => void start()}>
                Повторить
              </Button>
              {onUseLegacy && <Button onClick={onUseLegacy}>Текст и предложения</Button>}
            </span>
          </div>
        )}

        <div className="food-voice__controls">
          <button
            type="button"
            className={`food-voice__big-mic food-voice__big-mic--${orbState}`}
            aria-label={micLabel}
            disabled={actionDisabled}
            onClick={() => {
              if (phase === "connected") {
                void toggleMic();
              } else if (phase !== "connecting") {
                void start();
              }
            }}
          >
            {phase === "connected" && micOn ? (
              <span className="food-voice__stop-square" aria-hidden="true" />
            ) : (
              <IconMic size={28} aria-hidden="true" />
            )}
          </button>
          {phase !== "error" && onUseLegacy && (
            <Button size="s" variant="ghost" onClick={onUseLegacy}>
              Текст и предложения
            </Button>
          )}
        </div>
        {!online && phase !== "connected" && <p className="page__state">Нужна сеть.</p>}
      </div>
    </Sheet>
  );
}
