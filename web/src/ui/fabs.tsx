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
} from "react";
import { createPortal } from "react-dom";

import type { FoodVoiceScreen } from "../features/food/voice";
import { navigate, useRoute } from "../router/router";
import { Button, Sheet } from "./controls";
import { IconMic, IconPlus } from "./icons";

/*
 * Floating actions of the shell.
 *
 * Two buttons live in the bottom-right corner on every screen: the shared
 * voice assistant «Куби» at the bottom and the primary action of the current
 * screen or tab right above it. Screens do not render the buttons themselves:
 * they register what the action is (`useFabAction`) and, for the voice sheet,
 * which food context it speaks for (`useRegisterVoiceFab`). That keeps one
 * button per action instead of a header button and a FAB doing the same thing.
 */

/* ---------- Feature action ---------- */

interface FabEntry {
  label: string;
  run: () => void;
}

interface VoiceFabValue {
  workspaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  available: boolean;
}

interface FabStore {
  register: (entry: FabEntry) => () => void;
  registerVoice: (value: VoiceFabValue) => () => void;
}

const FabContext = createContext<FabStore | null>(null);
const VoiceFabContext = createContext<VoiceFabValue | null>(null);
const FabHiddenContext = createContext(false);
const FabStackContext = createContext<HTMLDivElement | null>(null);

/** Current scroll-hidden state of the shared corner stack. */
export function useFabHidden(): boolean {
  return useContext(FabHiddenContext);
}

/** Renders a floating action inside the single shared corner stack. */
export function FabPortal({ children }: { children: ReactNode }) {
  const target = useContext(FabStackContext);
  return target ? createPortal(children, target) : <>{children}</>;
}

/**
 * Holds the registered actions and renders the primary-action FAB. Mounted
 * once at the root, so every screen (and every test that renders a screen
 * through `renderWithHost`) has the same floating button.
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

  const store = useMemo(() => ({ register, registerVoice }), [register, registerVoice]);
  const entry = entries.current[entries.current.length - 1] ?? null;
  const voice = voiceEntries.current[voiceEntries.current.length - 1] ?? null;
  // The whole corner stack shares one visibility state, so the voice, feature,
  // receipt and week buttons fold away as one block on scroll down.
  const hidden = useVoiceFabHidden();
  const [stack, setStack] = useState<HTMLDivElement | null>(null);

  return (
    <FabContext.Provider value={store}>
      <VoiceFabContext.Provider value={voice}>
        <FabHiddenContext.Provider value={hidden}>
          <FabStackContext.Provider value={stack}>
            {children}
            <div
              ref={setStack}
              className={hidden ? "cv-fab-stack cv-fab-stack--hidden" : "cv-fab-stack"}
            >
              <VoiceAssistantFab />
              {entry && (
                <button
                  type="button"
                  className={hidden ? "cv-fab cv-fab--feature cv-fab--hidden" : "cv-fab cv-fab--feature"}
                  aria-label={entry.label}
                  aria-hidden={hidden || undefined}
                  tabIndex={hidden ? -1 : undefined}
                  title={entry.label}
                  onClick={() => entry.run()}
                >
                  <IconPlus size={20} aria-hidden="true" />
                </button>
              )}
            </div>
          </FabStackContext.Provider>
        </FabHiddenContext.Provider>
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
 * Declares the food voice context of the current screen. Outside food nothing
 * is registered, and the assistant explains where voice commands work.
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

/* ---------- Scroll-hide reducer (shared with the food FABs) ---------- */

/** Distance from the page top within which the FAB is always shown. */
export const VOICE_FAB_TOP_THRESHOLD_PX = 48;

/** Scroll travel from the anchor before the visibility flips. */
export const VOICE_FAB_SCROLL_DELTA_PX = 8;

export interface VoiceFabScrollState {
  hidden: boolean;
  /** Scroll position the current visibility was decided at. */
  anchorY: number;
}

/**
 * Pure scroll-hide reducer: near the top the FAB shows; moving down past the
 * delta from the anchor hides it; moving up past the delta shows it again.
 */
export function reduceVoiceFabScroll(state: VoiceFabScrollState, scrollY: number): VoiceFabScrollState {
  const y = Math.max(0, scrollY);
  if (y <= VOICE_FAB_TOP_THRESHOLD_PX) {
    return { hidden: false, anchorY: y };
  }
  if (y - state.anchorY > VOICE_FAB_SCROLL_DELTA_PX) {
    return { hidden: true, anchorY: y };
  }
  if (state.anchorY - y > VOICE_FAB_SCROLL_DELTA_PX) {
    return { hidden: false, anchorY: y };
  }
  return state;
}

/** Tracks the shell FAB visibility from the window scroll position. */
export function useVoiceFabHidden(): boolean {
  const [state, setState] = useState<VoiceFabScrollState>(() => ({
    hidden: false,
    anchorY: typeof window === "undefined" ? 0 : window.scrollY,
  }));
  const stateRef = useRef(state);
  stateRef.current = state;

  useEffect(() => {
    function onScroll() {
      const next = reduceVoiceFabScroll(stateRef.current, window.scrollY);
      stateRef.current = next;
      setState(next);
    }
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);

  return state.hidden;
}

/* ---------- Voice FAB ---------- */

// The sheet is heavy and opens only on tap: load it on demand, keeping it out
// of the first-paint chunk.
const VoiceMic = lazy(() => import("../features/food/VoiceSheet").then((module) => ({ default: module.VoiceMic })));

const SECTION_PROMPTS: Record<string, string> = {
  reminders: "«Напомни выпить таблетку в 21:00»",
  food: "«Поставь на завтра плов вместо ужина»",
  craft: "«Сколько осталось белого бисера?»",
  profile: "«Создай токен для нового MCP-клиента»",
};

function sectionOf(route: string): string {
  if (route.startsWith("/food")) {
    return "food";
  }
  if (route.startsWith("/craft")) {
    return "craft";
  }
  if (route.startsWith("/profile") || route.startsWith("/tokens")) {
    return "profile";
  }
  return "reminders";
}

/** The shared «Куби» FAB: the real voice sheet inside food, an honest note elsewhere. */
export function VoiceAssistantFab() {
  const route = useRoute();
  const voice = useVoiceFab();
  const hidden = useFabHidden();
  const [open, setOpen] = useState(false);
  const section = sectionOf(route);

  if (voice?.available) {
    return (
      <div className="cv-voice-fab">
        <Suspense fallback={null}>
          <VoiceMic
            workspaceId={voice.workspaceId}
            screen={voice.screen}
            week={voice.week}
            variant="fab"
            hidden={hidden}
          />
        </Suspense>
      </div>
    );
  }

  return (
    <>
      <button
        type="button"
        className={hidden ? "cv-fab cv-fab--voice cv-fab--hidden" : "cv-fab cv-fab--voice"}
        aria-label="Голосовой ассистент Куби"
        title="Спросить Куби"
        tabIndex={hidden ? -1 : undefined}
        onClick={() => setOpen(true)}
      >
        <IconMic size={22} aria-hidden="true" />
      </button>
      {open && (
        <AssistantSheet
          section={section}
          unavailable={voice !== null}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

/**
 * Honest unavailable state of the assistant: no fake recording, no disabled
 * microphone. It says where voice commands work today and links there.
 */
function AssistantSheet({
  section,
  unavailable,
  onClose,
}: {
  section: string;
  /** True inside food when the voice backend is not configured. */
  unavailable: boolean;
  onClose: () => void;
}) {
  const prompt = SECTION_PROMPTS[section] ?? SECTION_PROMPTS.reminders;
  return (
    <Sheet title="Куби" onClose={onClose}>
      <div className="cv-assistant">
        <p className="cv-assistant__lead">Голосовой ассистент · общий для всех разделов</p>
        <p className="cv-assistant__text">
          {unavailable
            ? "Голосовой ассистент не подключён в этом пространстве. В «Покушать» остаются текстовые команды и поле «Что изменить?»."
            : "Голосовые команды сейчас работают в разделе «Покушать». Здесь ассистент откроется на том же экране, без записи микрофона."}
        </p>
        <p className="cv-assistant__prompt" aria-label="Пример команды">
          {prompt}
        </p>
        <Button
          variant="primary"
          block
          onClick={() => {
            onClose();
            navigate("/food");
          }}
        >
          Открыть «Покушать»
        </Button>
      </div>
    </Sheet>
  );
}
