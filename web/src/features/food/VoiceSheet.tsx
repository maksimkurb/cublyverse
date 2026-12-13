// Voice input sheet (DESIGN §7, story F9-4): the mic button of the «Неделя»,
// «Купить» and «Дома» screens, `MediaRecorder` capture with a 60 s cap and the
// streamed `POST /food/voice` answer (transcript first, then the proposal or a
// reply). The confirmation reuses `ProposalCard`, so applying from the sheet
// and from the proposals list behave the same. Text input is the fallback
// when recording is unavailable or recognition failed.

import { useEffect, useRef, useState } from "react";

import { useOptionalUser } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { Button, Notice, Sheet } from "../../ui/controls";
import { IconMic } from "../../ui/icons";
import { ProposalCard } from "./Proposals";
import {
  blobToBase64,
  MAX_VOICE_SECONDS,
  pickVoiceMime,
  sendFoodVoiceRequest,
  useFoodVoiceAvailable,
  useVoiceOnline,
  voiceErrorText,
  type FoodVoiceBody,
  type FoodVoiceEvent,
  type FoodVoiceScreen,
} from "./voice";
import type { FoodProposal } from "../../api/client";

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
 * the proposal. Closed mid-flight, it stops the recorder and aborts the fetch.
 */
export function VoiceSheet({ workspaceId, screen, week, currentUserId, onClose }: VoiceSheetProps) {
  const host = useHost();
  const online = useVoiceOnline();
  const [phase, setPhase] = useState<VoicePhase>(() =>
    typeof MediaRecorder === "undefined" ? { name: "edit" } : { name: "record" },
  );
  const [elapsed, setElapsed] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [draft, setDraft] = useState("");
  const [proposal, setProposal] = useState<FoodProposal | null>(null);
  const [reply, setReply] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [mime] = useState<string | null>(() => pickVoiceMime());
  const [sending, setSending] = useState(false);

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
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
    setPhase({ name: "working" });
    let seenEvent = false;
    const onEvent = (event: FoodVoiceEvent) => {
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

  async function startRecording() {
    setFailure(null);
    setElapsed(0);
    setTranscript("");
    setDraft("");
    setProposal(null);
    setReply(null);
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
    recorder.start();
    setPhase({ name: "record" });
    stopTimer();
    timerRef.current = setInterval(() => {
      setElapsed((prev) => {
        if (prev + 1 >= MAX_VOICE_SECONDS) {
          try {
            recorderRef.current?.stop();
          } catch {
            // Already stopped.
          }
          return MAX_VOICE_SECONDS;
        }
        return prev + 1;
      });
    }, 1000);
  }

  function stopRecording() {
    try {
      recorderRef.current?.stop();
    } catch {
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
    if (!autoStarted.current && phase.name === "record" && typeof MediaRecorder !== "undefined") {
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
              Запись {formatElapsed(elapsed)} / {formatElapsed(MAX_VOICE_SECONDS)}. Скажите, что изменить.
            </p>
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
              {transcript ? `Расшифровка: «${transcript}»` : sending ? "Распознаю…" : "Отправлено."}
            </p>
            <span className="food-dialog__actions">
              <Button variant="ghost" onClick={cancelWork}>
                Отмена
              </Button>
            </span>
          </>
        )}

        {phase.name === "edit" && (
          <>
            {mime === null && (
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
              {typeof MediaRecorder !== "undefined" && (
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
              {typeof MediaRecorder !== "undefined" && (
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
}

/**
 * Mic button of one food screen. Hidden without `features.food_voice`;
 * disabled offline with a «нужна сеть» note.
 */
export function VoiceMic({ workspaceId, screen, week }: VoiceMicProps) {
  const available = useFoodVoiceAvailable();
  const online = useVoiceOnline();
  const currentUserId = useOptionalUser()?.id ?? null;
  const [open, setOpen] = useState(false);
  if (!available) {
    return null;
  }
  return (
    <>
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
      {open && <VoiceSheet workspaceId={workspaceId} screen={screen} week={week} currentUserId={currentUserId} onClose={() => setOpen(false)} />}
    </>
  );
}
