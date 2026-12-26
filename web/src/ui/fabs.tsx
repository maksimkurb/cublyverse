import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";
import { createPortal } from "react-dom";

import type { VoiceScreen } from "../features/food/voice";
import { setQueryParam } from "../router/router";
import { BottomBar } from "./BottomBar";
import { Sheet } from "./controls";
import { IconMic, IconSend } from "./icons";

/*
 * Actions of the shell.
 *
 * Every screen shares one bottom bar: the primary action of the current
 * screen or tab («+»), a line that opens the Kubi chat and the microphone of
 * the shared voice assistant. Screens do not render the buttons themselves:
 * they register what the action is (`useFabAction`) and, for the voice sheet,
 * which food context it speaks for (`useRegisterVoiceFab`). That keeps one
 * button per action instead of a header button and a FAB doing the same thing.
 */

/** Prompt of the bar's text line on each screen. */
const ASK_LABELS: Record<VoiceScreen, string> = {
  reminders: "Напомнить…",
  craft: "Спросить о материалах…",
  profile: "Спросить Куби…",
  home: "Добавить домой…",
  week: "Что приготовить…",
  shop: "Добавить в покупки…",
  catalog: "Рецепт или продукты…",
  cook: "Спросить Куби…",
};

/* ---------- Feature action ---------- */

interface FabEntry {
  label: string;
  run: () => void;
}

interface VoiceFabValue {
  workspaceId: string;
  screen: VoiceScreen;
  week: string;
  available: boolean;
}

interface FabStore {
  register: (entry: FabEntry) => () => void;
  registerVoice: (value: VoiceFabValue) => () => void;
  registerField: () => () => void;
}

const FabContext = createContext<FabStore | null>(null);
const VoiceFabContext = createContext<VoiceFabValue | null>(null);
const FabStackContext = createContext<HTMLElement | null>(null);
const FieldSlotContext = createContext<HTMLElement | null>(null);

/** Renders an extra action inside the shared bottom bar. */
export function FabPortal({ children }: { children: ReactNode }) {
  const target = useContext(FabStackContext);
  return target ? createPortal(children, target) : <>{children}</>;
}

export interface AskFieldProps {
  label: string;
  placeholder: string;
  /** Name of the send button. */
  submitLabel: string;
  value: string;
  maxLength: number;
  busy?: boolean;
  inputRef?: Ref<HTMLInputElement>;
  onChange: (value: string) => void;
  onSubmit: () => void;
  /** Shown right above the bar, for example when to remind. */
  above?: ReactNode;
}

/**
 * Turns the text line of the bottom bar into a field of the screen: what is
 * typed goes straight to the screen, without the assistant. The microphone
 * stays until there is something to send.
 */
export function AskField({ label, placeholder, submitLabel, value, maxLength, busy = false, inputRef, onChange, onSubmit, above }: AskFieldProps) {
  const store = useContext(FabContext);
  const target = useContext(FieldSlotContext);
  useEffect(() => store?.registerField(), [store]);
  if (!target) {
    return null;
  }
  return createPortal(
    <form
      className="kb-ask__form"
      onSubmit={(event) => {
        event.preventDefault();
        if (value.trim() && !busy) {
          onSubmit();
        }
      }}
    >
      {above && <div className="kb-ask__above">{above}</div>}
      <input
        ref={inputRef}
        className="kb-ask__input"
        aria-label={label}
        placeholder={placeholder}
        enterKeyHint="done"
        autoComplete="off"
        maxLength={maxLength}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
      {value.trim() !== "" && (
        <button type="submit" className="kb-ask__send" aria-label={submitLabel} title={submitLabel} disabled={busy}>
          <IconSend size={22} aria-hidden="true" />
        </button>
      )}
    </form>,
    target,
  );
}

/**
 * Holds the registered actions and renders the bottom bar. Mounted once at
 * the root, so every screen (and every test that renders a screen through
 * `renderWithHost`) has the same buttons.
 */
export function FabProvider({ children }: { children: ReactNode }) {
  const entries = useRef<FabEntry[]>([]);
  const voiceEntries = useRef<VoiceFabValue[]>([]);
  const [, force] = useReducer((tick: number) => tick + 1, 0);

  const register = useCallback((entry: FabEntry) => {
    entries.current = [...entries.current, entry];
    force();
    return () => {
      entries.current = entries.current.filter((item) => item !== entry);
      force();
    };
  }, []);

  const registerVoice = useCallback((value: VoiceFabValue) => {
    voiceEntries.current = [...voiceEntries.current, value];
    force();
    return () => {
      voiceEntries.current = voiceEntries.current.filter((item) => item !== value);
      force();
    };
  }, []);

  const [fields, setFields] = useState(0);
  const registerField = useCallback(() => {
    setFields((count) => count + 1);
    return () => setFields((count) => count - 1);
  }, []);
  const [fieldSlot, setFieldSlot] = useState<HTMLDivElement | null>(null);

  const store = useMemo(() => ({ register, registerVoice, registerField }), [register, registerVoice, registerField]);
  const entry = entries.current[entries.current.length - 1] ?? null;
  const voice = voiceEntries.current[voiceEntries.current.length - 1] ?? null;
  const [stack, setStack] = useState<HTMLSpanElement | null>(null);
  const [unavailableOpen, setUnavailableOpen] = useState(false);

  return (
    <FabContext.Provider value={store}>
      <VoiceFabContext.Provider value={voice}>
          <FabStackContext.Provider value={stack}>
            <FieldSlotContext.Provider value={fieldSlot}>{children}</FieldSlotContext.Provider>
            {(entry || voice || fields > 0) && (
              <BottomBar
                askLabel={voice ? ASK_LABELS[voice.screen] : undefined}
                entry={entry}
                extraRef={setStack}
                fieldRef={fields > 0 ? setFieldSlot : undefined}
                onAsk={
                  voice
                    ? () =>
                        voice.available
                          ? setQueryParam("assistant", "chat")
                          : setUnavailableOpen(true)
                    : null
                }
                mic={<VoiceAssistantFab />}
              />
            )}
            {unavailableOpen && voice && !voice.available && (
              <AssistantSheet onClose={() => setUnavailableOpen(false)} />
            )}
          </FabStackContext.Provider>
      </VoiceFabContext.Provider>
    </FabContext.Provider>
  );
}

/**
 * Registers the primary action of the screen (or of the open tab) for the
 * feature FAB. `null` clears it (for example while a subpage is open). The
 * latest handler is always used without re-registering on every render.
 */
export function useFabAction(label: string | null, onSelect: () => void): void {
  const store = useContext(FabContext);
  const runRef = useRef(onSelect);
  runRef.current = onSelect;

  useEffect(() => {
    if (!store || !label) {
      return;
    }
    return store.register({ label, run: () => runRef.current() });
  }, [store, label]);
}

/* ---------- Shared voice assistant ---------- */

/**
 * Declares the voice context of the current screen. Settings and any screen
 * that does not register a context get no microphone button at all.
 */
export function useRegisterVoiceFab(value: VoiceFabValue | null): void {
  const store = useContext(FabContext);
  useEffect(() => {
    if (!store || !value) {
      return;
    }
    return store.registerVoice(value);
    // The context is re-registered only when its parts change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [store, value?.workspaceId, value?.screen, value?.week, value?.available]);
}

function useVoiceFab(): VoiceFabValue | null {
  return useContext(VoiceFabContext);
}

/* ---------- Voice FAB ---------- */

// The sheet is heavy and opens only on tap: load it on demand, keeping it out
// of the first-paint chunk.
const VoiceMic = lazy(() => import("../features/food/VoiceSheet").then((module) => ({ default: module.VoiceMic })));

/** The shared «Куби» FAB: the real assistant sheet on every registered module. */
export function VoiceAssistantFab() {
  const voice = useVoiceFab();
  const [open, setOpen] = useState(false);

  // No registered context (settings, loading screens) means no microphone
  // button: settings intentionally has no voice entry at all.
  if (!voice) {
    return null;
  }

  if (voice.available) {
    return (
      <div className="cv-voice-fab">
        <Suspense fallback={null}>
          <VoiceMic
            workspaceId={voice.workspaceId}
            screen={voice.screen}
            week={voice.week}
            variant="fab"
          />
        </Suspense>
      </div>
    );
  }

  return (
    <>
      <button
        type="button"
        className="cv-fab cv-fab--voice"
        aria-label="Голосовой ассистент Куби"
        title="Спросить Куби"
        onClick={() => setOpen(true)}
      >
        <IconMic size={22} aria-hidden="true" />
      </button>
      {open && <AssistantSheet onClose={() => setOpen(false)} />}
    </>
  );
}

/** Honest unavailable state: the assistant backend is not configured. */
function AssistantSheet({ onClose }: { onClose: () => void }) {
  return (
    <Sheet title="Куби" onClose={onClose}>
      <div className="cv-assistant">
        <p className="cv-assistant__lead">Голосовой ассистент · общий для всех разделов</p>
        <p className="cv-assistant__text">
          Голосовой ассистент не подключён в этом пространстве. Попросите владельца сервера включить голос и
          ассистента.
        </p>
      </div>
    </Sheet>
  );
}
