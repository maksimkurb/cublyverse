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
  type ReasoningMessagePartComponent,
  type ToolCallMessagePartComponent,
} from "@assistant-ui/react";
import { useAgUiRuntime } from "@assistant-ui/react-ag-ui";
import { useEffect, useMemo, useRef, useState } from "react";

import { useOptionalUser } from "../auth/AuthProvider";
import type { FoodProposal } from "../api/client";
import { ProposalCard } from "../features/food/Proposals";
import { IconMic } from "../ui/icons";
import { createDictationAdapter, LevelMeter } from "./dictation";
import { createAssistantAgent, newThreadId, type AssistantContext } from "./agent";
import { createGenerativeToolkit, type AssistantActions } from "./generative";
import { toolStepLabel } from "./toolLabels";

const Reasoning: ReasoningMessagePartComponent = ({ text, status }) => (
  <details className="cv-chat__reasoning" open={status.type === "running"}>
    <summary>{status.type === "running" ? "Думаю…" : "Рассуждения"}</summary>
    <p>{text}</p>
  </details>
);

const ToolStep: ToolCallMessagePartComponent = ({ toolName, status }) => (
  <div className="cv-chat__tool" data-status={status.type}>
    {toolStepLabel(toolName)}
    {status.type === "running" ? "…" : ""}
  </div>
);

/** Name of the synthetic tool call the server uses to carry a pending food proposal. */
const PROPOSAL_TOOL = "food_proposal";

/** Pending food proposal of the thread, drawn with the same card as the proposals list. */
function ProposalToolCard({ args, workspaceId }: { args: unknown; workspaceId: string }) {
  const user = useOptionalUser();
  return <ProposalCard spaceId={workspaceId} proposal={args as FoodProposal} currentUserId={user?.id ?? null} />;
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

function Composer({ meter, autoDictate }: { meter: LevelMeter; autoDictate: boolean }) {
  const aui = useAui();
  const dictating = useAuiState((s) => s.composer.dictation !== undefined);
  useAutoSendDictation();
  useEffect(() => {
    if (autoDictate) {
      aui.composer().startDictation();
    }
  }, [aui, autoDictate]);
  return (
    <ComposerPrimitive.Root className="cv-chat__composer">
      {dictating && <DictationGlow meter={meter} />}
      <ComposerPrimitive.Input
        className="cv-chat__input"
        placeholder={dictating ? "Слушаю…" : "Напишите Куби…"}
        rows={1}
      />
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

function Text({ text }: { text: string }) {
  return <p className="cv-chat__text">{text}</p>;
}

function UserMessage() {
  return (
    <MessagePrimitive.Root className="cv-chat__msg cv-chat__msg--user">
      <MessagePrimitive.Parts components={{ Text }} />
    </MessagePrimitive.Root>
  );
}

function makeAssistantMessage(workspaceId: string) {
  const ProposalStep: ToolCallMessagePartComponent = ({ args }) => (
    <ProposalToolCard args={args} workspaceId={workspaceId} />
  );
  const tools = { by_name: { [PROPOSAL_TOOL]: ProposalStep }, Fallback: ToolStep };
  return function AssistantMessage() {
    return (
      <MessagePrimitive.Root className="cv-chat__msg cv-chat__msg--assistant">
        <MessagePrimitive.Parts components={{ Text, Reasoning, tools }} />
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
}

/** The chat thread with its composer; mount it inside a sheet. */
export function AssistantChat({ context, actions, threadId: given, autoDictate = false }: AssistantChatProps) {
  const [threadId] = useState(() => given ?? newThreadId());
  const contextRef = useRef(context);
  useEffect(() => {
    contextRef.current = context;
  }, [context]);
  const agent = useMemo(() => createAssistantAgent(threadId, () => contextRef.current), [threadId]);
  const meter = useMemo(() => new LevelMeter(), []);
  const dictation = useMemo(() => createDictationAdapter({ meter }), [meter]);
  const runtime = useAgUiRuntime({
    agent,
    adapters: { dictation },
    onError: (error) => console.error("assistant chat", error),
  });
  const toolkit = useMemo(() => createGenerativeToolkit(actions), [actions]);
  const AssistantMessage = useMemo(() => makeAssistantMessage(context.workspaceId), [context.workspaceId]);
  const config = AuiConfig({ tools: Tools({ toolkit }) });

  return (
    <AssistantRuntimeProvider runtime={runtime} config={config}>
      <ThreadPrimitive.Root className="cv-chat">
        <ThreadPrimitive.Viewport className="cv-chat__viewport">
          <AuiIf condition={(s) => s.thread.isEmpty}>
            <div className="cv-chat__empty">
              <svg className="cv-chat__spark" viewBox="0 0 48 48" width="44" height="44" aria-hidden="true">
                {Array.from({ length: 12 }, (_, i) => (
                  <line
                    key={i}
                    x1="24"
                    y1="5"
                    x2="24"
                    y2="16"
                    transform={`rotate(${i * 30} 24 24)`}
                    stroke="currentColor"
                    strokeWidth="3.2"
                    strokeLinecap="round"
                  />
                ))}
              </svg>
              <p className="cv-chat__greeting">Чем могу помочь?</p>
              <p className="cv-chat__hint">Напоминания, склад, профиль — спросите или продиктуйте.</p>
            </div>
          </AuiIf>
          <ThreadPrimitive.Messages components={{ UserMessage, AssistantMessage }} />
        </ThreadPrimitive.Viewport>
        <Composer meter={meter} autoDictate={autoDictate} />
      </ThreadPrimitive.Root>
    </AssistantRuntimeProvider>
  );
}
