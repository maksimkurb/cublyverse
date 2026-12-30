// Chat of the shared assistant «Куби»: assistant-ui over an AG-UI run. The
// thread streams text and reasoning, shows tool steps, and renders the cards
// the model draws with `present` (assistant-ui's own generative UI). The
// server keeps the conversation under the thread id, so a LiveKit voice
// session of the same thread shares it.

import {
  AssistantRuntimeProvider,
  AuiConfig,
  AuiIf,
  ComposerPrimitive,
  MessagePrimitive,
  ThreadPrimitive,
  Tools,
  useAui,
  useAuiState,
  type ToolCallMessagePartComponent,
} from "@assistant-ui/react";
import { useAgUiRuntime } from "@assistant-ui/react-ag-ui";
import { useEffect, useMemo, useRef, useState } from "react";

import { useOptionalUser } from "../auth/AuthProvider";
import type { FoodProposal } from "../api/client";
import { ProposalCard } from "../features/food/Proposals";
import { homeRouteFor } from "../features/registry";
import { useRoute } from "../router/router";
import { appOfRoute } from "../ui/apps";
import { IconMic, IconSpeaker, IconSpeakerOff } from "../ui/icons";
import { Kubi, KUBI_SIZE, type KubiApp } from "../ui/kubi/Kubi";
import { createDictationAdapter, LevelMeter } from "./dictation";
import { createAssistantAgent, newThreadId, type AssistantContext } from "./agent";
import { CardBoundary } from "./cards/CardBoundary";
import { cardRenderers, OutcomeCards } from "./cards/registry";
import { CardEnvContext } from "./cards/env";
import { isRec } from "./cards/shapes";
import { createGenerativeToolkit, type AssistantActions } from "./generative";
import { SentenceSplitter, setSpeakEnabled, SpeechPlayer, useSpeakEnabled } from "./speech";
import { Thinking } from "./Thinking";
import { ToolStep } from "./ToolStep";

import "./chat.css";


/** Name of the synthetic tool call the server uses to carry a pending food proposal. */
const PROPOSAL_TOOL = "food_proposal";

function isProposal(args: unknown): args is FoodProposal {
  return isRec(args) && typeof args.id === "string" && Array.isArray(args.ops) && Array.isArray(args.memories);
}

/** A finished call without a proposal in it is a fault to report, not to hide. */
function NoProposal(): never {
  throw new Error("food_proposal call without a proposal");
}

/**
 * Pending food proposal of the thread, drawn with the same card as the
 * proposals list. The call starts before its arguments arrive (they are `{}`
 * then), so there is nothing to draw until they are here.
 */
function ProposalToolCard({ args, complete, workspaceId }: { args: unknown; complete: boolean; workspaceId: string }) {
  const user = useOptionalUser();
  if (isProposal(args)) {
    return <ProposalCard spaceId={workspaceId} proposal={args} currentUserId={user?.id ?? null} />;
  }
  return complete ? (
    <CardBoundary>
      <NoProposal />
    </CardBoundary>
  ) : null;
}

/** Gradient glow above the input while the microphone listens; it swells with the voice. */
function DictationGlow({ meter }: { meter: LevelMeter }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(
    () =>
      meter.subscribe((level) => {
        ref.current?.style.setProperty("--level", level.toFixed(2));
      }),
    [meter],
  );
  return <div ref={ref} className="cv-chat__glow" aria-hidden="true" />;
}

/** Sends the dictated text shortly after the recording ends, so the user sees it land in the input. */
function useAutoSendDictation() {
  const aui = useAui();
  const dictating = useAuiState((s) => s.composer.dictation !== undefined);
  const wasDictating = useRef(false);
  useEffect(() => {
    if (wasDictating.current && !dictating) {
      const end = aui.composer().getState().lastDictationEnd;
      const text = aui.composer().getState().text.trim();
      if (text && (!end || end.reason === "stopped")) {
        const timer = setTimeout(() => aui.composer().send(), 600);
        wasDictating.current = dictating;
        return () => clearTimeout(timer);
      }
    }
    wasDictating.current = dictating;
    return undefined;
  }, [aui, dictating]);
}

/**
 * Reads the answer aloud while it streams in: every finished sentence goes to
 * the speech player; the voice stops when the user sends, dictates or turns it
 * off.
 */
function useSpeakAnswers(player: SpeechPlayer, enabled: boolean) {
  const messages = useAuiState((s) => s.thread.messages);
  const running = useAuiState((s) => s.thread.isRunning);
  const dictating = useAuiState((s) => s.composer.dictation !== undefined);
  const splitter = useRef(new SentenceSplitter());
  const current = useRef<string | null>(null);
  const wasEnabled = useRef(false);

  // Browsers allow audio only after a gesture: wake the context on every tap.
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const wake = () => player.unlock();
    window.addEventListener("pointerdown", wake, { passive: true });
    window.addEventListener("keydown", wake);
    return () => {
      window.removeEventListener("pointerdown", wake);
      window.removeEventListener("keydown", wake);
    };
  }, [player, enabled]);

  useEffect(() => {
    if (!enabled || dictating) {
      player.stop();
    }
  }, [player, enabled, dictating]);

  useEffect(() => () => player.stop(), [player]);

  useEffect(() => {
    const last = messages[messages.length - 1];
    if (!enabled) {
      wasEnabled.current = false;
      return;
    }
    if (!last) {
      return;
    }
    const text = last.content
      .map((part) => (part.type === "text" ? part.text : ""))
      .filter((part) => part !== "")
      .join("\n");
    if (last.role === "user") {
      player.stop();
      splitter.current.reset();
      current.current = null;
      wasEnabled.current = true;
      return;
    }
    if (last.role !== "assistant") {
      return;
    }
    if (!wasEnabled.current) {
      // The voice was just turned on: an answer that already exists stays silent.
      wasEnabled.current = true;
      current.current = last.id;
      splitter.current.consume(text);
      return;
    }
    if (current.current !== last.id) {
      current.current = last.id;
      splitter.current.reset();
    }
    const sentences = running ? splitter.current.push(text) : splitter.current.flush(text);
    for (const sentence of sentences) {
      player.speak(sentence);
    }
  }, [messages, running, enabled, player]);
}

function SpeakToggle({ player }: { player: SpeechPlayer }) {
  const on = useSpeakEnabled();
  return (
    <button
      type="button"
      className="cv-chat__send cv-chat__speak"
      aria-label={on ? "Выключить озвучку" : "Включить озвучку"}
      aria-pressed={on}
      title={on ? "Озвучка включена" : "Озвучка выключена"}
      onClick={() => {
        if (on) {
          player.stop();
        } else {
          player.unlock();
        }
        setSpeakEnabled(!on);
      }}
    >
      {on ? <IconSpeaker size={20} aria-hidden="true" /> : <IconSpeakerOff size={20} aria-hidden="true" />}
    </button>
  );
}

function Composer({
  meter,
  autoDictate,
  player,
  canSpeak,
}: {
  meter: LevelMeter;
  autoDictate: boolean;
  player: SpeechPlayer;
  canSpeak: boolean;
}) {
  const app = useKubiApp();
  const speakOn = useSpeakEnabled() && canSpeak;
  useSpeakAnswers(player, speakOn);
  const aui = useAui();
  const dictating = useAuiState((s) => s.composer.dictation !== undefined);
  useAutoSendDictation();
  const running = useAuiState((s) => s.thread.isRunning);
  // A long text takes the whole width, the buttons move under it. It stays so
  // until the input is empty: going back by height would flip back and forth.
  const [tall, setTall] = useState(false);
  const noText = useAuiState((s) => s.composer.text === "");
  if (tall && noText) {
    setTall(false);
  }
  useEffect(() => {
    if (autoDictate) {
      aui.composer().startDictation();
    }
  }, [aui, autoDictate]);
  return (
    <ComposerPrimitive.Root className={tall ? "cv-chat__composer cv-chat__composer--tall" : "cv-chat__composer"}>
      {dictating && <DictationGlow meter={meter} />}
      {(dictating || running) && (
        // The head scrolls away with the thread: the state stays in sight here.
        <span className="cv-chat__state" role="status" aria-label={dictating ? "Куби слушает" : "Куби отвечает"}>
          <Kubi app={app} mood={dictating ? "listen" : "talk"} fill={0.7} size={32} />
        </span>
      )}
      <ComposerPrimitive.Input
        className="cv-chat__input"
        placeholder={dictating ? "Слушаю…" : "Напишите Куби…"}
        rows={1}
        onHeightChange={(height) => {
          if (height > 48) {
            setTall(true);
          }
        }}
      />
      {canSpeak && <SpeakToggle player={player} />}
      {dictating ? (
        <ComposerPrimitive.StopDictation className="cv-chat__send cv-chat__mic cv-chat__mic--on" aria-label="Готово">
          <IconMic size={20} aria-hidden="true" />
        </ComposerPrimitive.StopDictation>
      ) : (
        <ComposerPrimitive.Dictate className="cv-chat__send cv-chat__mic" aria-label="Диктовать">
          <IconMic size={20} aria-hidden="true" />
        </ComposerPrimitive.Dictate>
      )}
      <AuiIf condition={(s) => !s.thread.isRunning}>
        <ComposerPrimitive.Send className="cv-chat__send" aria-label="Отправить">
          ↑
        </ComposerPrimitive.Send>
      </AuiIf>
      <AuiIf condition={(s) => s.thread.isRunning}>
        <ComposerPrimitive.Cancel className="cv-chat__send" aria-label="Остановить">
          ■
        </ComposerPrimitive.Cancel>
      </AuiIf>
    </ComposerPrimitive.Root>
  );
}

/** From the address, not from the document: its attribute changes only after the first drawing. */
function useKubiApp(): KubiApp {
  const route = useRoute();
  const user = useOptionalUser();
  return appOfRoute(route === "/" ? homeRouteFor(user) : route);
}

/**
 * Kubi at the start of the thread, scrolling away with it: it listens to
 * dictation, talks while the answer streams. One size for an empty and a
 * filled thread, so the first message does not make it jump.
 */
function ChatHead() {
  const app = useKubiApp();
  const dictating = useAuiState((s) => s.composer.dictation !== undefined);
  const running = useAuiState((s) => s.thread.isRunning);
  const empty = useAuiState((s) => s.thread.messages.length === 0);
  const mood = dictating ? "listen" : running ? "talk" : "calm";
  const title = dictating ? "Слушаю" : running ? "Отвечаю" : empty ? "Чем могу помочь?" : "Что ещё?";
  return (
    <div className="cv-chat__head">
      <p className="cv-chat__greeting">{title}</p>
      <Kubi app={app} mood={mood} fill={0.7} size={KUBI_SIZE} />
    </div>
  );
}

function Text({ text }: { text: string }) {
  return <p className="cv-chat__text">{text}</p>;
}

/** The thoughts live in one line above the answer, see `Thinking`. */
const NoReasoning = () => null;

function UserMessage() {
  return (
    <MessagePrimitive.Root className="cv-chat__msg cv-chat__msg--user">
      <MessagePrimitive.Parts components={{ Text }} />
    </MessagePrimitive.Root>
  );
}

function makeAssistantMessage(workspaceId: string) {
  const ProposalStep: ToolCallMessagePartComponent = ({ args, status }) => (
    <ProposalToolCard args={args} complete={status.type === "complete"} workspaceId={workspaceId} />
  );
  const tools = { by_name: { ...cardRenderers(ToolStep), [PROPOSAL_TOOL]: ProposalStep }, Fallback: ToolStep };
  return function AssistantMessage() {
    return (
      <MessagePrimitive.Root className="cv-chat__msg cv-chat__msg--assistant">
        <Thinking />
        <MessagePrimitive.Parts components={{ Text, Reasoning: NoReasoning, tools }} />
        <OutcomeCards />
        <MessagePrimitive.Error>
          <p className="cv-chat__error">Не получилось ответить. Попробуйте ещё раз.</p>
        </MessagePrimitive.Error>
      </MessagePrimitive.Root>
    );
  };
}

export interface AssistantChatProps {
  context: AssistantContext;
  /** `$action` handlers of the cards the assistant draws. */
  actions?: AssistantActions;
  /** Keep the thread (and its server conversation) across remounts. */
  threadId?: string;
  /** Start listening as soon as the chat opens (the mic button opened it). */
  autoDictate?: boolean;
  /** Closes the sheet the chat sits in; cards that open a screen call it. */
  onClose?: () => void;
}

/** The chat thread with its composer; mount it inside a sheet. */
export function AssistantChat({ context, actions, threadId: given, autoDictate = false, onClose }: AssistantChatProps) {
  const [threadId] = useState(() => given ?? newThreadId());
  const contextRef = useRef(context);
  useEffect(() => {
    contextRef.current = context;
  }, [context]);
  const agent = useMemo(() => createAssistantAgent(threadId, () => contextRef.current), [threadId]);
  const meter = useMemo(() => new LevelMeter(), []);
  const player = useMemo(() => new SpeechPlayer(), []);
  const canSpeak = useOptionalUser()?.features?.assistant_tts === true;
  const dictation = useMemo(() => createDictationAdapter({ meter }), [meter]);
  const runtime = useAgUiRuntime({
    agent,
    adapters: { dictation },
    onError: (error) => console.error("assistant chat", error),
  });
  const toolkit = useMemo(() => createGenerativeToolkit(actions), [actions]);
  const AssistantMessage = useMemo(() => makeAssistantMessage(context.workspaceId), [context.workspaceId]);
  const config = AuiConfig({ tools: Tools({ toolkit }) });
  const cardEnv = useMemo(() => ({ workspaceId: context.workspaceId, close: onClose }), [context.workspaceId, onClose]);

  return (
    <AssistantRuntimeProvider runtime={runtime} config={config}>
      <CardEnvContext.Provider value={cardEnv}>
      <ThreadPrimitive.Root className="cv-chat">
        <ThreadPrimitive.Viewport className="cv-chat__viewport">
          <ChatHead />
          <AuiIf condition={(s) => s.thread.isEmpty}>
            <div className="cv-chat__empty">
              <p className="cv-chat__hint">Напоминания, продукты, склад — спросите или продиктуйте.</p>
            </div>
          </AuiIf>
          <ThreadPrimitive.Messages components={{ UserMessage, AssistantMessage }} />
        </ThreadPrimitive.Viewport>
        <Composer meter={meter} autoDictate={autoDictate} player={player} canSpeak={canSpeak} />
      </ThreadPrimitive.Root>
      </CardEnvContext.Provider>
    </AssistantRuntimeProvider>
  );
}
