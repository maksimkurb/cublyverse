import type { ReactNode, Ref } from "react";

import { IconPlus } from "./icons";

import "./BottomBar.css";
import "./kubi/tokens.css";

/**
 * The bottom ask bar of the «Живой Куби» shell: «+» of the current screen, a
 * text line that opens the Kubi chat (or a field the screen types into), any extra actions portalled in by the
 * screen (the receipt scan), and the microphone. It replaces the floating
 * button stack; the section navigation sits right below it on a phone and
 * in the sidebar on a wide screen.
 */

export interface BottomBarProps {
  /** Primary action of the current screen, registered via `useFabAction`. */
  entry: { label: string; run: () => void } | null;
  /** The text line opens the chat; absent when no voice context is registered. */
  onAsk: (() => void) | null;
  /** Prompt shown in the text line. */
  askLabel?: string;
  /** Microphone button (voice context of the current screen). */
  mic: ReactNode;
  /** Set while the screen types into the bar itself (`AskField`). */
  fieldRef?: Ref<HTMLDivElement>;
  /** DOM node extra actions portal into (receipt scan). */
  extraRef?: Ref<HTMLSpanElement>;
}

export function BottomBar({ entry, onAsk, askLabel = "Спросить Куби…", mic, extraRef, fieldRef }: BottomBarProps) {
  return (
    <div className="kb-askbar">
      <div className="kb-ask">
        {entry ? (
          <button type="button" className="kb-ask__plus" aria-label={entry.label} title={entry.label} onClick={() => entry.run()}>
            <IconPlus size={22} aria-hidden="true" />
          </button>
        ) : fieldRef ? null : (
          <span className="kb-ask__plus kb-ask__plus--empty" aria-hidden="true" />
        )}
        {fieldRef ? (
          <div ref={fieldRef} className="kb-ask__field" />
        ) : onAsk ? (
          <button type="button" className="kb-ask__text" aria-label="Спросить Куби" onClick={onAsk}>
            {askLabel}
          </button>
        ) : (
          <span className="kb-ask__text kb-ask__text--static" aria-hidden="true">
            {askLabel}
          </span>
        )}
        <span ref={extraRef} className="kb-ask__extra" />
        {mic}
      </div>
    </div>
  );
}
