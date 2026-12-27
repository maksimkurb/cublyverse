import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";

import { canDraw, paintKubi, type Scene } from "./painter";
import { idleMove, REACTIONS, steam, TUMBLE, type Moment, type Move } from "./poses";
import { frameKey, WASH_ROWS, type Look, type Wash } from "./voxels";

/**
 * When Kubi is drawn. The battery comes first: a picture is painted only when
 * it differs from the last one, frames are asked for only during a movement of
 * about a second, and an idle Kubi blinks from a timer every few seconds. When
 * nobody touches the screen for a while it dozes off, and then there are no
 * timers either. Off screen, in a hidden page and with reduced motion nothing
 * moves at all.
 *
 * A screen calls `kubiReact("jump")` after an action succeeded; exactly one
 * mounted Kubi plays it. Nothing here re-renders React.
 */

export type KubiReaction = keyof typeof REACTIONS;

/** Reaction name → length in ms. */
export const KUBI_REACTIONS = Object.fromEntries(Object.entries(REACTIONS).map(([name, move]) => [name, move.ms])) as Record<KubiReaction, number>;

const POKES: KubiReaction[] = ["giggle", "spin", "boing"];
/** This many taps within the window make Kubi dizzy. */
const DIZZY_TAPS = 5;
const DIZZY_WINDOW_MS = 2500;

/** Without a touch for this long Kubi dozes off. */
export const AWAKE_MS = 45_000;
const IDLE_MIN_MS = 2600;
const IDLE_SPREAD_MS = 2400;
const TALK_GAP_MS = 500;
const TUMBLE_GAP_MS = 700;
/** One layer of the level. */
const LAYER_MS = 55;
/** One row of the new colour after a change of the section. */
const WASH_MS = 35;
/** A movement waits out a longer stall of the page instead of jumping over it. */
const MAX_STEP_MS = 50;
/** Fast screens do not need more than about 60 pictures a second. */
const FRAME_MS = 14;

const INTERACTIVE =
  'button, a, input, textarea, select, label, summary, [role="button"], [role="tab"], [role="switch"], [role="checkbox"], [tabindex]:not([tabindex="-1"])';

export interface KubiState extends Look {
  shadow: boolean;
  steam: boolean;
  tumbling: boolean;
  still: boolean;
  /** Too small for idle movements. */
  small: boolean;
  /** The one in the head of a screen: it is repainted when the section changes. */
  head: boolean;
}

interface Member {
  element: HTMLElement;
  context: CanvasRenderingContext2D | null;
  state: KubiState;
  onScreen: boolean;
  playing: KubiReaction | null;
  until: number;
  timer: number;
  taps: number[];
  move: Move | null;
  /** How much of the movement has been shown, in ms. */
  shown: number;
  /** Next idle movement. */
  idle: number;
  turn: number;
  /** Shown level; it follows `state.layers` one layer at a time. */
  layers: number;
  layerAt: number;
  /** The colour it still wears from the previous section. */
  wash: Wash | null;
  washAt: number;
  asleep: boolean;
  painted: string;
}

/** Mounted Kubis in mount order: the last one is the newest. */
const members: Member[] = [];
/**
 * What the last Kubi in the head of a screen looked like. The next screen mounts its own, in
 * the same place, and it takes over that colour and repaints itself.
 */
let last: Pick<Look, "app" | "layers"> | null = null;
let frame = 0;
let lastTouch = 0;

export function prefersReducedMotion(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function topDialog(): Element | null {
  const dialogs = document.querySelectorAll('[role="dialog"], [role="alertdialog"]');
  return dialogs.length > 0 ? dialogs[dialogs.length - 1] : null;
}

/** The newest visible Kubi, preferring one inside the topmost dialog. */
function pick(): Member | undefined {
  const visible = members.filter((member) => member.onScreen && !member.state.still);
  const dialog = topDialog();
  const inDialog = dialog ? visible.filter((member) => dialog.contains(member.element)) : [];
  return (inDialog.length > 0 ? inDialog : visible).at(-1);
}

// --- drawing ----------------------------------------------------------------

function paint(member: Member): void {
  const { context, state, move } = member;
  if (!context) {
    return;
  }
  const t = move ? Math.min(1, member.shown / move.ms) : 1;
  const moment: Moment = move ? move.at(t) : member.asleep ? { frame: { eyes: "shut" } } : {};
  const bits = [...(state.steam ? steam(move ? t : 0) : []), ...(moment.bits ?? [])];
  const look: Look = { mascot: state.mascot, app: state.app, mood: state.mood, layers: member.layers, ...(member.wash ? { wash: member.wash } : {}) };
  const scene: Scene = { look, frame: moment.frame ?? {}, pose: moment.pose ?? {}, bits, shadow: state.shadow };
  const { width, height } = context.canvas;
  const key = `${width}x${height}|${frameKey(look, scene.frame)}|${JSON.stringify([scene.pose, bits, scene.shadow])}`;
  if (key !== member.painted) {
    member.painted = key;
    paintKubi(context, scene);
  }
}

const moving = (member: Member) => member.move !== null || member.wash !== null || member.layers !== member.state.layers;
const allowed = (member: Member) => member.onScreen && !document.hidden && !prefersReducedMotion();

let lastFrame = 0;

function tick(now: number): void {
  frame = 0;
  if (now - lastFrame >= FRAME_MS) {
    // Zero: nothing moved before this frame, so the movement starts with it.
    const passed = lastFrame ? Math.min(MAX_STEP_MS, now - lastFrame) : 0;
    lastFrame = now;
    for (const member of members) {
      if (!moving(member) || !allowed(member)) {
        continue;
      }
      if (member.layers !== member.state.layers && now - member.layerAt >= LAYER_MS) {
        member.layerAt = now;
        member.layers += Math.sign(member.state.layers - member.layers);
      }
      if (member.wash && now - member.washAt >= WASH_MS) {
        member.washAt = now;
        const rows = member.wash.rows + 1;
        member.wash = rows > WASH_ROWS.to ? null : { ...member.wash, rows };
      }
      if (member.move) {
        member.shown += passed;
        if (member.shown >= member.move.ms) {
          member.move = null;
          scheduleIdle(member);
        }
      }
      paint(member);
    }
  }
  requestFrames();
}

/** Asks for the next frame only while something moves. */
function requestFrames(): void {
  if (!frame && members.some((member) => moving(member) && member.context && allowed(member))) {
    frame = requestAnimationFrame(tick);
  } else if (!frame) {
    lastFrame = 0;
  }
}

function startMove(member: Member, move: Move): void {
  window.clearTimeout(member.idle);
  member.idle = 0;
  member.asleep = false;
  member.move = move;
  member.shown = 0;
  requestFrames();
}

function scheduleIdle(member: Member): void {
  window.clearTimeout(member.idle);
  member.idle = 0;
  const { state } = member;
  if (!member.context || !allowed(member) || state.still || (state.small && !state.tumbling)) {
    return;
  }
  const gap = state.tumbling ? TUMBLE_GAP_MS : state.mood === "talk" ? TALK_GAP_MS : IDLE_MIN_MS + Math.random() * IDLE_SPREAD_MS;
  member.idle = window.setTimeout(() => {
    member.idle = 0;
    if (member.state.tumbling) {
      startMove(member, TUMBLE);
    } else if (Date.now() - lastTouch < AWAKE_MS) {
      startMove(member, idleMove(member.state.mood, member.turn));
      member.turn += 1;
    } else {
      // Only a calm Kubi shuts its eyes; the other faces keep saying their thing.
      member.asleep = true;
      if (member.state.mood === "calm") {
        paint(member);
      }
    }
  }, gap);
}

function onTouch(): void {
  lastTouch = Date.now();
  for (const member of members) {
    if (member.asleep) {
      member.asleep = false;
      paint(member);
      scheduleIdle(member);
    }
  }
}

/** Starts or stops everything after the page or a Kubi came into view or left it. */
function refresh(): void {
  for (const member of members) {
    const on = allowed(member);
    member.element.toggleAttribute("data-paused", document.hidden || !member.onScreen);
    if (!on) {
      window.clearTimeout(member.idle);
      member.idle = 0;
      member.move = null;
      member.wash = null;
      member.layers = member.state.layers;
      paint(member);
    } else if (!member.idle && !member.move && !member.asleep) {
      scheduleIdle(member);
    }
  }
  if (frame && document.hidden) {
    cancelAnimationFrame(frame);
    frame = 0;
  }
  requestFrames();
}

// --- reactions --------------------------------------------------------------

function stop(member: Member): void {
  window.clearTimeout(member.timer);
  member.playing = null;
  member.element.removeAttribute("data-r");
}

function play(member: Member, reaction: KubiReaction): void {
  stop(member);
  member.element.setAttribute("data-r", reaction);
  member.playing = reaction;
  member.until = Date.now() + KUBI_REACTIONS[reaction];
  member.timer = window.setTimeout(() => stop(member), KUBI_REACTIONS[reaction]);
  startMove(member, REACTIONS[reaction]);
}

/** Plays a reaction on one Kubi; a no-op with reduced motion or a hidden page. */
export function kubiReact(reaction: KubiReaction): void {
  if (document.hidden || prefersReducedMotion()) {
    return;
  }
  const member = pick();
  if (member) {
    play(member, reaction);
  }
}

// Taps are hit-tested instead of listening on Kubi itself, so the travelling
// Kubi keeps `pointer-events: none`: it never blocks a button or a scroll.
function onClick(event: MouseEvent): void {
  const target = event.target instanceof Element ? event.target : null;
  if (!target || target.closest(INTERACTIVE) || prefersReducedMotion()) {
    return;
  }
  const dialog = topDialog();
  for (let index = members.length - 1; index >= 0; index -= 1) {
    const member = members[index];
    const { element } = member;
    if (dialog && !(dialog.contains(element) && dialog.contains(target))) {
      continue;
    }
    // A Kubi scrolled under the sticky strip is not the thing being tapped.
    if (target.closest(".kb-strip") && !element.closest(".kb-fly")) {
      continue;
    }
    const rect = element.getBoundingClientRect();
    const { clientX: x, clientY: y } = event;
    if (rect.width === 0 || x < rect.left || x > rect.right || y < rect.top || y > rect.bottom) {
      continue;
    }
    if (member.playing === "dizzy") {
      return;
    }
    const now = Date.now();
    member.taps = [...member.taps.filter((at) => now - at < DIZZY_WINDOW_MS), now];
    if (member.taps.length >= DIZZY_TAPS) {
      member.taps = [];
      play(member, "dizzy");
    } else {
      // Never the same poke twice in a row.
      const choices = POKES.filter((poke) => poke !== member.playing);
      play(member, choices[Math.floor(Math.random() * choices.length)]);
    }
    return;
  }
}

const TOUCHES = ["pointerdown", "keydown", "scroll"] as const;

function listen(): void {
  lastFrame = 0;
  lastTouch = Date.now();
  document.addEventListener("click", onClick, true);
  document.addEventListener("visibilitychange", refresh);
  for (const type of TOUCHES) {
    document.addEventListener(type, onTouch, { capture: true, passive: true });
  }
}

function unlisten(): void {
  document.removeEventListener("click", onClick, true);
  document.removeEventListener("visibilitychange", refresh);
  for (const type of TOUCHES) {
    document.removeEventListener(type, onTouch, { capture: true });
  }
  cancelAnimationFrame(frame);
  frame = 0;
}

/** Registers a Kubi and draws it; returns the ref for its box, which holds one canvas. */
export function useKubiMotion(state: KubiState, pixels: number): RefObject<HTMLSpanElement> {
  const ref = useRef<HTMLSpanElement>(null);
  const memberRef = useRef<Member | null>(null);
  const latest = useRef(state);
  latest.current = state;

  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) {
      return;
    }
    const canvas = element.querySelector("canvas");
    const member: Member = {
      element,
      context: canvas && canDraw() ? canvas.getContext("2d") : null,
      state: latest.current,
      onScreen: true,
      playing: null,
      until: 0,
      timer: 0,
      taps: [],
      move: null,
      shown: 0,
      idle: 0,
      turn: 0,
      layers: latest.current.layers,
      layerAt: 0,
      wash: null,
      washAt: 0,
      asleep: false,
      painted: "",
    };
    memberRef.current = member;
    const heir = member.state.head;
    if (heir && last && last.app !== member.state.app) {
      member.wash = { app: last.app, rows: WASH_ROWS.from };
      member.layers = last.layers;
    }
    if (heir) {
      last = { app: member.state.app, layers: member.state.layers };
    }
    if (members.length === 0) {
      listen();
    }
    members.push(member);
    const observer =
      typeof IntersectionObserver === "function"
        ? new IntersectionObserver((entries) => {
            member.onScreen = entries[entries.length - 1].isIntersecting;
            refresh();
          })
        : null;
    observer?.observe(element);
    refresh();
    return () => {
      observer?.disconnect();
      if (heir) {
        last = { app: member.wash?.app ?? member.state.app, layers: member.layers };
      }
      const interrupted = member.playing;
      const left = member.until - Date.now();
      stop(member);
      window.clearTimeout(member.idle);
      memberRef.current = null;
      members.splice(members.indexOf(member), 1);
      if (members.length === 0) {
        unlisten();
      }
      // A sheet that closes right after its action hands the reaction over.
      if (interrupted && left > 0 && !document.hidden) {
        const next = pick();
        if (next) {
          play(next, interrupted);
        }
      }
    };
  }, []);

  const { mascot, app, mood, layers, shadow, steam: steaming, tumbling, still, small } = state;
  useLayoutEffect(() => {
    const member = memberRef.current;
    if (!member) {
      return;
    }
    const before = member.state;
    member.state = latest.current;
    if (before.app !== app && member.state.head) {
      member.wash = { app: before.app, rows: WASH_ROWS.from };
    }
    if (!allowed(member)) {
      member.layers = layers;
      member.wash = null;
    }
    // A new `width` attribute also empties the canvas.
    paint(member);
    if (before.mood !== mood || before.tumbling !== tumbling) {
      member.asleep = false;
      member.turn = 0;
      if (tumbling && !member.playing && allowed(member)) {
        startMove(member, TUMBLE);
      } else if (!member.move) {
        scheduleIdle(member);
      }
    }
    requestFrames();
  }, [mascot, app, mood, layers, shadow, steaming, tumbling, still, small, pixels]);

  // The effect above only sees changes: a Kubi that starts out tumbling moves at once.
  useEffect(() => {
    const member = memberRef.current;
    if (member?.state.tumbling && !member.move && allowed(member)) {
      startMove(member, TUMBLE);
    }
  }, []);
  return ref;
}
