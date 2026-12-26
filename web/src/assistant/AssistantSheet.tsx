// Bottom sheet of the shared assistant: one chat thread; the mic of its
// composer dictates into the input.

import { lazy, Suspense } from "react";

import { Sheet } from "../ui/controls";
import type { AssistantContext } from "./agent";

const AssistantChat = lazy(() => import("./AssistantChat").then((m) => ({ default: m.AssistantChat })));

export interface AssistantSheetProps {
  context: AssistantContext;
  /** The same thread id keeps one server conversation while the sheet is reopened. */
  threadId?: string;
  onClose: () => void;
  /** Start dictation right away (the mic button opened the sheet). */
  autoDictate?: boolean;
}

export function AssistantSheet({ context, threadId, onClose, autoDictate }: AssistantSheetProps) {
  return (
    <Sheet title="Куби" onClose={onClose} className="cv-chat-sheet" swipeGuard="draft">
      <Suspense fallback={<p className="cv-chat__hint">Загрузка…</p>}>
        <AssistantChat context={context} threadId={threadId} autoDictate={autoDictate} onClose={onClose} />
      </Suspense>
    </Sheet>
  );
}
