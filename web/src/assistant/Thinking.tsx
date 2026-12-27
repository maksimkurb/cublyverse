// One line above the answer for everything the model thinks. The thoughts are
// not streamed at the reader: while they run there is only a shimmering label,
// afterwards they can be opened by a tap.

import { useAuiState } from "@assistant-ui/react";

export function Thinking() {
  const running = useAuiState((s) => s.message.status?.type === "running");
  // Text on its way means the thinking is over; steps of tools do not.
  const answering = useAuiState((s) => {
    const last = s.message.content.at(-1);
    return last?.type === "text" && last.text.trim() !== "";
  });
  const thoughts = useAuiState((s) =>
    s.message.content
      .flatMap((part) => (part.type === "reasoning" ? [part.text.trim()] : []))
      .filter(Boolean)
      .join("\n\n"),
  );
  if (running && !answering) {
    return (
      <div className="cv-chat__reasoning" role="status">
        <span className="cv-chat__shimmer">Размышляю…</span>
      </div>
    );
  }
  if (!thoughts) {
    return null;
  }
  return (
    <details className="cv-chat__reasoning">
      <summary>Ход мыслей</summary>
      <p>{thoughts}</p>
    </details>
  );
}
