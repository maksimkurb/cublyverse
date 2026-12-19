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
  type ReasoningMessagePartComponent,
  type ToolCallMessagePartComponent,
} from "@assistant-ui/react";
import { useAgUiRuntime } from "@assistant-ui/react-ag-ui";
import { useEffect, useMemo, useRef, useState } from "react";

import { useOptionalUser } from "../auth/AuthProvider";
import type { FoodProposal } from "../api/client";
import { ProposalCard } from "../features/food/Proposals";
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
}

/** The chat thread with its composer; mount it inside a sheet. */
export function AssistantChat({ context, actions, threadId: given }: AssistantChatProps) {
  const [threadId] = useState(() => given ?? newThreadId());
  const contextRef = useRef(context);
  useEffect(() => {
    contextRef.current = context;
  }, [context]);
  const agent = useMemo(() => createAssistantAgent(threadId, () => contextRef.current), [threadId]);
  const runtime = useAgUiRuntime({ agent, onError: (error) => console.error("assistant chat", error) });
  const toolkit = useMemo(() => createGenerativeToolkit(actions), [actions]);
  const AssistantMessage = useMemo(() => makeAssistantMessage(context.workspaceId), [context.workspaceId]);
  const config = AuiConfig({ tools: Tools({ toolkit }) });

  return (
    <AssistantRuntimeProvider runtime={runtime} config={config}>
      <ThreadPrimitive.Root className="cv-chat">
        <ThreadPrimitive.Viewport className="cv-chat__viewport">
          <AuiIf condition={(s) => s.thread.isEmpty}>
            <p className="cv-chat__hint">Спросите что угодно: напоминания, склад, профиль.</p>
          </AuiIf>
          <ThreadPrimitive.Messages components={{ UserMessage, AssistantMessage }} />
        </ThreadPrimitive.Viewport>
        <ComposerPrimitive.Root className="cv-chat__composer">
          <ComposerPrimitive.Input className="cv-chat__input" placeholder="Напишите Куби…" rows={1} />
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
      </ThreadPrimitive.Root>
    </AssistantRuntimeProvider>
  );
}
