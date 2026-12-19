// Bottom sheet of the shared assistant: the chat thread plus a mic button
// that hands over to the live voice dialog.

import { lazy, Suspense } from "react";

import { Button, Sheet } from "../ui/controls";
import { IconMic } from "../ui/icons";
import type { AssistantContext } from "./agent";

const AssistantChat = lazy(() => import("./AssistantChat").then((m) => ({ default: m.AssistantChat })));

export interface AssistantSheetProps {
  context: AssistantContext;
  /** The same thread id keeps one server conversation while the sheet is reopened. */
  threadId?: string;
  onClose: () => void;
  onVoice: () => void;
}

export function AssistantSheet({ context, threadId, onClose, onVoice }: AssistantSheetProps) {
  return (
    <Sheet title="Куби" onClose={onClose} className="cv-chat-sheet">
      <div className="cv-chat-sheet__tools">
        <Button size="s" variant="ghost" onClick={onVoice}>
          <IconMic aria-hidden="true" /> Голосом
        </Button>
      </div>
      <Suspense fallback={<p className="cv-chat__hint">Загрузка…</p>}>
        <AssistantChat context={context} threadId={threadId} />
      </Suspense>
    </Sheet>
  );
}
