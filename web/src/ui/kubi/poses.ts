import type { Bit, Pose } from "./painter";
import type { Frame, KubiMood } from "./voxels";

/** What Kubi does at one moment of a movement. */
export interface Moment {
  pose?: Pose;
  frame?: Frame;
  bits?: Bit[];
}

export interface Move {
  ms: number;
  /** `t` runs from 0 to 1. Every move starts and ends at rest. */
  at: (t: number) => Moment;
}

const part = (t: number, from: number, to: number) => Math.min(1, Math.max(0, (t - from) / (to - from)));
/** A throw: up and down again. */
const arc = (t: number) => 4 * t * (1 - t);
const smooth = (t: number) => t * t * (3 - 2 * t);
const step = (t: number, count: number) => Math.min(count - 1, Math.floor(t * count));
const wave = (t: number, turns: number) => Math.sin(t * Math.PI * 2 * turns);
/** 1 in the middle, 0 at both ends: a hold with soft edges. */
const hold = (t: number, edge = 0.2) => smooth(Math.min(1, t / edge, (1 - t) / edge));

const CONFETTI = Array.from({ length: 16 }, (_, i) => ({
  x: Math.cos(i * 2.4) * (6 + (i % 4)),
  y: 7 + (i % 5) * 1.6,
  colour: ["#ffd23f", "#ff6f7d", "#ffffff", "#48b3dd"][i % 4],
  delay: (i % 5) * 0.05,
}));

function confetti(t: number): Bit[] {
  return CONFETTI.flatMap(({ x, y, colour, delay }) => {
    const k = part(t, 0.12 + delay, 0.85);
    return k > 0 && k < 1 ? [{ x: x * (0.4 + k), y: y + 9 * k - 16 * k * k, size: 1.1, colour }] : [];
  });
}

const STARS = "#ffd23f";

/** One-shot reactions, see `kubiReact`. */
export const REACTIONS = {
  /** Done: a leap and a small second hop. */
  jump: {
    ms: 850,
    at: (t) => ({
      pose: { lift: 4.2 * arc(part(t, 0, 0.6)) + 1.3 * arc(part(t, 0.62, 0.95)) },
      frame: { eyes: "happy", mouth: "big", ear: t < 0.6 },
    }),
  },
  /** Saved: two nods. */
  nod: { ms: 900, at: (t) => ({ pose: { nod: 13 * Math.abs(wave(t, 1)) }, frame: { mouth: "smile", eyes: t > 0.2 && t < 0.8 ? "happy" : undefined } }) },
  /** A small everyday yes. */
  hop: { ms: 550, at: (t) => ({ pose: { lift: 2.4 * arc(t) }, frame: { mouth: "big", ear: t < 0.5 } }) },
  celebrate: {
    ms: 1600,
    at: (t) => ({
      pose: {
        lift: 4 * arc(part(t, 0.05, 0.45)) + 2.4 * arc(part(t, 0.48, 0.74)) + 1.2 * arc(part(t, 0.76, 0.96)),
        yaw: 360 * smooth(part(t, 0.05, 0.45)),
      },
      frame: { eyes: "happy", mouth: "big", ear: step(t, 8) % 2 === 1, tail: [0, 1, 0, -1][step(t, 12) % 4] },
      bits: confetti(t),
    }),
  },
  /** Something went into the stock: a block falls into the head. */
  drop: {
    ms: 1100,
    at: (t) => {
      const fall = part(t, 0.05, 0.42);
      return {
        pose: { lift: 1.8 * arc(part(t, 0.45, 0.8)) },
        frame: t < 0.42 ? { up: true, mouth: "o" } : { eyes: "happy", mouth: "big" },
        bits: fall < 1 ? [{ x: -1.5, y: 24 - 9 * fall * fall, size: 3, colour: "#ffd23f" }] : [],
      };
    },
  },
  alarm: {
    ms: 1800,
    at: (t) => ({
      pose: { roll: 8 * wave(t, 7) * (1 - t), lift: 1.6 * arc(part(t, 0, 0.14)) },
      frame: { eyes: "wide", mouth: "o", ear: step(t, 14) % 2 === 1 },
      bits: step(t, 8) % 2 === 0 ? [-10.5, 9.5].flatMap((x) => [10, 13].map((y) => ({ x, y, size: 1.2, colour: "#ff5d73" }))) : [],
    }),
  },
  /** Did not work. */
  shake: { ms: 900, at: (t) => ({ pose: { yaw: 26 * wave(t, 2) * (1 - t * 0.5) }, frame: { eyes: "no", mouth: "sad" } }) },
  /** Comes down after the turns of a long job. */
  land: {
    ms: 1000,
    at: (t) => ({
      pose: { yaw: -180 * (1 - smooth(part(t, 0, 0.4))), lift: 3 * (1 - part(t, 0, 0.4) ** 2) + 1.4 * arc(part(t, 0.42, 0.75)) },
      frame: { eyes: "happy", mouth: "big" },
      bits: confetti(part(t, 0.2, 1)),
    }),
  },
  giggle: { ms: 900, at: (t) => ({ pose: { roll: 6 * wave(t, 3) * (1 - t) }, frame: { eyes: "happy", mouth: "big", ear: step(t, 6) % 2 === 1 } }) },
  spin: { ms: 1000, at: (t) => ({ pose: { yaw: 360 * smooth(t), lift: 2 * arc(t) }, frame: { eyes: "happy" } }) },
  /** Startled by a finger. */
  boing: { ms: 800, at: (t) => ({ pose: { lift: 3 * arc(part(t, 0, 0.45)) + arc(part(t, 0.5, 0.75)) }, frame: { eyes: "wide", mouth: "o", ear: t < 0.45 } }) },
  dizzy: {
    ms: 2400,
    at: (t) => ({
      pose: { roll: 7 * wave(t, 2) * hold(t), yaw: 14 * wave(t, 1.5) * hold(t) },
      frame: { eyes: "dizzy", mouth: "o" },
      bits: [0, 1, 2].map((index) => {
        const angle = t * Math.PI * 4 + (index * Math.PI * 2) / 3;
        return { x: 8 * Math.cos(angle) - 0.6, y: 19 + 1.6 * Math.sin(angle), size: 1.3, colour: STARS };
      }),
    }),
  },
} as const satisfies Record<string, Move>;

/** A turn in the air while something is being put together. */
export const TUMBLE: Move = { ms: 1100, at: (t) => ({ pose: { yaw: 360 * smooth(t), lift: 2.6 * arc(t) }, frame: { mouth: "o" } }) };

const BLINK: Move = { ms: 140, at: (t) => ({ frame: { blink: t < 1 } }) };
const TWITCH: Move = { ms: 260, at: (t) => ({ frame: { ear: t < 1 } }) };
const WAG: Move = { ms: 1200, at: (t) => ({ frame: { tail: [0, 1, 0, -1, 0, 1, 0, 0][step(t, 8)] } }) };
const GLANCE: Move = { ms: 1500, at: (t) => ({ frame: { look: t < 0.08 || t > 0.92 ? 0 : 1 }, pose: { yaw: 7 * hold(t) } }) };

/** The small thing a mood does now and then. Between two of them nothing is drawn. */
export const MOOD_MOVES: Record<KubiMood, Move> = {
  calm: GLANCE,
  glad: { ms: 700, at: (t) => ({ pose: { lift: 1.4 * arc(part(t, 0, 0.55)) + 0.7 * arc(part(t, 0.58, 1)) } }) },
  wait: { ms: 2000, at: (t) => ({ frame: { look: [0, -1, -1, 0, 1, 1, 0][step(t, 7)] }, pose: { yaw: 9 * wave(t, 1) * -1 } }) },
  worry: { ms: 700, at: (t) => ({ pose: { dx: 0.25 * wave(t, 6) * hold(t) } }) },
  cook: { ms: 1500, at: (t) => ({ pose: { roll: 3 * wave(t, 2) * hold(t) }, frame: { mouth: step(t, 6) % 3 === 1 ? "smile" : "big" } }) },
  almost: { ms: 1300, at: (t) => ({ pose: { nod: -8 * hold(t) }, frame: { up: t > 0.1 && t < 0.9 } }) },
  talk: { ms: 1500, at: (t) => ({ frame: { mouth: (["big", "o", "smile", "big", "o", "big", "smile", "big"] as const)[step(t, 8)] }, pose: { yaw: 4 * wave(t, 1) } }) },
  listen: { ms: 1400, at: (t) => ({ pose: { roll: -7 * hold(t), nod: 4 * hold(t) } }) },
  wink: { ms: 700, at: (t) => ({ frame: { wink: t > 0.05 && t < 0.95 }, pose: { roll: 4 * hold(t, 0.3) } }) },
};

/** The order in which an idle Kubi moves. */
export function idleMove(mood: KubiMood, turn: number): Move {
  if (mood === "talk") {
    return MOOD_MOVES.talk;
  }
  return [BLINK, MOOD_MOVES[mood], BLINK, turn % 8 < 4 ? TWITCH : WAG][turn % 4];
}

/** Steam over the pot: it rises by whole steps while Kubi stirs. */
export function steam(t: number): Bit[] {
  return [-4, 0, 4].map((x, index) => {
    const phase = (step(t, 6) + index * 2) % 6;
    return { x: x + (phase % 2 ? 0.6 : 0), y: 20 + phase * 0.8, size: 1.4, colour: "#ffffff", alpha: 0.9 - phase * 0.12 };
  });
}
