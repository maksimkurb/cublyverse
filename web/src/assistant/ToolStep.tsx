// The text step of a tool call; a run of equal steps is one line.

import { useAuiState, type ToolCallMessagePartComponent } from "@assistant-ui/react";

import { READ_TOOL_AREAS, stepOfRun, type AnswerPart } from "./cardRules";
import { TOOL_CARDS } from "./cards/registry";
import { toolResult } from "./cards/shapes";
import { toolStepLabel } from "./toolLabels";

/** The step label of a call, or null when the call draws something else. */
function stepLabel(part: AnswerPart): string | null {
  const name = part.toolName ?? "";
  if (name === "present" || name === "food_proposal") {
    return null;
  }
  // A finished write draws its card instead of the step.
  if (name in TOOL_CARDS && !(name in READ_TOOL_AREAS) && !part.isError && toolResult(part.result) !== null) {
    return null;
  }
  return toolStepLabel(name);
}

export const ToolStep: ToolCallMessagePartComponent = ({ toolName, toolCallId, status }) => {
  const parts = useAuiState((s) => s.message.content);
  const answering = useAuiState((s) => s.message.status?.type === "running");
  const running = status.type === "running";
  const run = stepOfRun(
    parts.map((part) => (part.type === "tool-call" ? { ...part, running: answering && part.result === undefined } : part)),
    toolCallId,
    stepLabel,
  );
  if (run.hidden) {
    return null;
  }
  const busy = running || run.running;
  return (
    <div className="cv-chat__tool" data-status={busy ? "running" : status.type}>
      {toolStepLabel(toolName)}
      {busy ? "…" : ""}
    </div>
  );
};
