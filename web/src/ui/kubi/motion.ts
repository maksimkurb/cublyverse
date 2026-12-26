import { useEffect, useRef, type RefObject } from "react";

import { createSolid, turnAngle, type KubiLook } from "./solid";

/**
 * One-shot Kubi reactions. A screen calls `kubiReact("jump")` after an action
 * succeeded; exactly one mounted Kubi plays it. Nothing here re-renders React:
 * the reaction is a `data-r` attribute on the SVG and `kubi.css` does the rest;
 * only the 3D turn (`spin`) is drawn frame by frame in `solid.ts`.
 */

/** Reaction name → length in ms (the CSS animations must fit in it). */
export const KUBI_REACTIONS = {
  jump: 950,
  nod: 1000,
  hop: 650,
  celebrate: 1700,
  drop: 1300,
  alarm: 1900,
  shake: 900,
  land: 1100,
  giggle: 900,
  spin: 1150,
  boing: 1000,
  dizzy: 2400,
} as const;

export type KubiReaction = keyof typeof KUBI_REACTIONS;

const POKES: KubiReaction[] = ["giggle", "spin", "boing"];
/** This many taps within the window make Kubi dizzy. */
const DIZZY_TAPS = 5;
const DIZZY_WINDOW_MS = 2500;

const INTERACTIVE =
  'button, a, input, textarea, select, label, summary, [role="button"], [role="tab"], [role="switch"], [role="checkbox"], [tabindex]:not([tabindex="-1"])';

interface Member {
  element: SVGSVGElement;
  onScreen: boolean;
  playing: KubiReaction | null;
  until: number;
  timer: number;
  taps: number[];
  look: RefObject<KubiLook>;
  /** Stops the 3D turn. */
  endTurn: (() => void) | null;
}

/** Mounted Kubis in mount order: the last one is the newest. */
const members: Member[] = [];

export function prefersReducedMotion(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function topDialog(): Element | null {
  const dialogs = document.querySelectorAll('[role="dialog"], [role="alertdialog"]');
  return dialogs.length > 0 ? dialogs[dialogs.length - 1] : null;
}

/** The newest visible Kubi, preferring one inside the topmost dialog. */
function pick(): Member | undefined {
  const visible = members.filter((member) => member.onScreen);
  const dialog = topDialog();
  const inDialog = dialog ? visible.filter((member) => dialog.contains(member.element)) : [];
  return (inDialog.length > 0 ? inDialog : visible).at(-1);
}

function stop(member: Member): void {
  window.clearTimeout(member.timer);
  member.playing = null;
  member.endTurn?.();
  member.endTurn = null;
  member.element.removeAttribute("data-r");
}

/** Swaps the drawing for a cube that turns once around its vertical axis. */
function turn(member: Member): void {
  const home = member.element.querySelector(".kb-idle > g");
  const look = member.look.current;
  if (!home || !look || typeof requestAnimationFrame !== "function") {
    return;
  }
  const solid = createSolid(home, look, home.querySelector(".kb-face"));
  const start = performance.now();
  let frame = 0;
  const step = (now: number) => {
    solid.draw(turnAngle(Math.min(1, Math.max(0, now - start) / KUBI_REACTIONS.spin)));
    frame = requestAnimationFrame(step);
  };
  solid.draw(0);
  frame = requestAnimationFrame(step);
  member.endTurn = () => {
    cancelAnimationFrame(frame);
    solid.remove();
  };
}

function play(member: Member, reaction: KubiReaction): void {
  stop(member);
  // Reading the layout restarts the CSS animation of a repeated reaction.
  member.element.getBoundingClientRect();
  member.element.setAttribute("data-r", reaction);
  member.playing = reaction;
  member.until = Date.now() + KUBI_REACTIONS[reaction];
  member.timer = window.setTimeout(() => stop(member), KUBI_REACTIONS[reaction]);
  if (reaction === "spin") {
    turn(member);
  }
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

function pauseAll(): void {
  for (const member of members) {
    member.element.toggleAttribute("data-paused", document.hidden || !member.onScreen);
  }
}

/** Registers a Kubi: it can react, and its loops pause off screen and in a hidden page. */
export function useKubiMotion(current: KubiLook): RefObject<SVGSVGElement> {
  const ref = useRef<SVGSVGElement>(null);
  const look = useRef(current);
  look.current = current;
  useEffect(() => {
    const element = ref.current;
    if (!element) {
      return;
    }
    const member: Member = { element, onScreen: true, playing: null, until: 0, timer: 0, taps: [], look, endTurn: null };
    if (members.length === 0) {
      document.addEventListener("click", onClick, true);
      document.addEventListener("visibilitychange", pauseAll);
    }
    members.push(member);
    const observer =
      typeof IntersectionObserver === "function"
        ? new IntersectionObserver((entries) => {
            member.onScreen = entries[entries.length - 1].isIntersecting;
            pauseAll();
          })
        : null;
    observer?.observe(element);
    pauseAll();
    return () => {
      observer?.disconnect();
      const interrupted = member.playing;
      const left = member.until - Date.now();
      stop(member);
      members.splice(members.indexOf(member), 1);
      if (members.length === 0) {
        document.removeEventListener("click", onClick, true);
        document.removeEventListener("visibilitychange", pauseAll);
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
  return ref;
}
