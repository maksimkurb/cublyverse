/**
 * Kubi as voxels. One integer grid holds the body and everything it wears, so
 * nothing can stretch or come apart: a face, an ear or a level changes by whole
 * voxels, and the body as a whole only moves and turns (`poses.ts`).
 *
 * x goes right, y up, z to the viewer. The body fills 0…11 on each axis.
 */

export const MASCOTS = ["cat", "cube", "bunny", "bear", "frog", "chick"] as const;
export type Mascot = (typeof MASCOTS)[number];

export type KubiApp = "reminders" | "craft" | "food" | "health" | "profile";
export type KubiMood = "wait" | "glad" | "worry" | "cook" | "almost" | "talk" | "listen" | "wink" | "calm";

type Eyes = "open" | "shut" | "happy" | "wide" | "no" | "dizzy";
type Mouth = "smile" | "flat" | "o" | "sad" | "big";

/** What changes while Kubi moves. Everything is discrete, so frames can be cached. */
export interface Frame {
  eyes?: Eyes;
  mouth?: Mouth;
  /** An eyelid of the mood face: false for one that is already shut. */
  blink?: boolean;
  wink?: boolean;
  /** The left ear (or the wings of the chick) twitches. */
  ear?: boolean;
  /** Tail to one side: -1, 0, 1. */
  tail?: number;
  /** Gaze by one voxel. */
  look?: number;
  up?: boolean;
}

export interface Look {
  mascot: Mascot;
  app: KubiApp;
  mood: KubiMood;
  /** Filled layers, 0…12. */
  layers: number;
  /** On the way from another section: from row `rows` up it still has that colour. */
  wash?: Wash;
}

export interface Wash {
  app: KubiApp;
  rows: number;
}

/** The rows a new colour climbs through: from the feet to the tips of the longest ears. */
export const WASH_ROWS = { from: -1, to: 18 };

/** [x, y, z, colour as 0xrrggbb] */
export type Voxel = [number, number, number, number];

export const SIZE = 12;
const LAST = SIZE - 1;

export const INK = 0x1b1a3a;
const WHITE = 0xffffff;
const PINK = 0xff9db0;
const CREAM = 0xfff4e2;
const YELLOW = 0xffcf33;
const RED = 0xff5d73;

/** Body colour and the pale body above the level, per mini-app. */
export const KUBI_COLOURS: Record<KubiApp, { body: number; pale: number }> = {
  reminders: { body: 0x7183f7, pale: 0xe4e8ff },
  craft: { body: 0x3fc296, pale: 0xdef7ec },
  food: { body: 0xff7f50, pale: 0xfff0d6 },
  health: { body: 0x48b3dd, pale: 0xddf2fb },
  profile: { body: 0xa585f2, pale: 0xeee6ff },
};

export function mix(a: number, b: number, t: number): number {
  const part = (shift: number) => {
    const from = (a >> shift) & 255;
    return Math.round(from + (((b >> shift) & 255) - from) * t) << shift;
  };
  return part(16) | part(8) | part(0);
}

type Dot = [number, number, number?];

/** Both eyes from the left one: moved to the right half, or mirrored. */
const pair = (dots: Dot[], mirrored = false): Dot[] => [
  ...dots,
  ...dots.map(([x, y, colour]): Dot => [mirrored ? LAST - x : x + 6, y, colour]),
];

const EYES: Record<Eyes, Dot[]> = {
  open: pair([[2, 5], [3, 5], [2, 6], [3, 6], [2, 7], [3, 7, WHITE]]),
  shut: pair([[2, 5], [3, 5]]),
  happy: pair([[1, 5], [2, 6], [3, 6], [4, 5]], true),
  wide: [
    ...([[1, 5], [2, 5], [3, 5], [1, 6], [2, 6], [3, 6], [1, 7], [2, 7], [3, 7, WHITE], [2, 8]] as Dot[]),
    ...([[8, 5], [9, 5], [10, 5], [8, 6], [9, 6], [10, 6], [8, 7], [9, 7], [10, 7, WHITE], [9, 8]] as Dot[]),
  ],
  no: pair([[1, 7], [2, 6], [3, 6], [2, 5], [1, 5]], true),
  dizzy: pair([[1, 7], [3, 7], [2, 6], [1, 5], [3, 5]], true),
};

const MOUTHS: Record<Mouth, Dot[]> = {
  smile: [[4, 3], [5, 2], [6, 2], [7, 3]],
  flat: [[5, 2], [6, 2]],
  o: [[5, 3], [6, 3], [5, 2], [6, 2]],
  sad: [[4, 2], [5, 3], [6, 3], [7, 2]],
  big: [[4, 3], [5, 3], [6, 3], [7, 3], [5, 2, RED], [6, 2, RED]],
};

/** Under a nose the round mouth starts one voxel lower. */
const NOSE_MOUTHS: Record<Mouth, Dot[]> = { ...MOUTHS, flat: [[5, 3], [6, 3]], o: [[5, 2], [6, 2]] };

interface Face {
  eyes: Eyes;
  mouth: Mouth;
}

const FACES: Record<KubiMood, Face> = {
  calm: { eyes: "open", mouth: "smile" },
  glad: { eyes: "happy", mouth: "big" },
  wait: { eyes: "open", mouth: "flat" },
  worry: { eyes: "open", mouth: "sad" },
  cook: { eyes: "open", mouth: "big" },
  almost: { eyes: "open", mouth: "smile" },
  talk: { eyes: "open", mouth: "big" },
  listen: { eyes: "open", mouth: "flat" },
  wink: { eyes: "open", mouth: "smile" },
};

const BROWS: Partial<Record<KubiMood, Dot[]>> = {
  wait: [[2, 10], [3, 10], [8, 9], [9, 9]],
  worry: [[1, 9], [2, 9], [3, 10], [8, 10], [9, 9], [10, 9]],
  almost: [[8, 10], [9, 10]],
};

export const voxelKey = (x: number, y: number, z: number): number => (x + 20) * 10000 + (y + 20) * 100 + z + 20;

export function buildVoxels(look: Look, frame: Frame = {}): Map<number, Voxel> {
  const { wash, ...rest } = look;
  const map = buildBody(rest, frame);
  if (wash) {
    for (const [key, voxel] of buildBody({ ...rest, app: wash.app }, frame)) {
      if (voxel[1] >= wash.rows) {
        map.set(key, voxel);
      }
    }
  }
  return map;
}

function buildBody({ mascot, app, mood, layers }: Look, frame: Frame): Map<number, Voxel> {
  const { body, pale } = KUBI_COLOURS[app];
  const map = new Map<number, Voxel>();
  const set = (x: number, y: number, z: number, colour: number) => {
    map.set(voxelKey(x, y, z), [x, y, z, colour]);
  };
  const cut = (x: number, y: number, z: number) => map.delete(voxelKey(x, y, z));
  const box = (x0: number, x1: number, y0: number, y1: number, z0: number, z1: number, colour: number) => {
    for (let x = x0; x <= x1; x += 1) {
      for (let y = y0; y <= y1; y += 1) {
        for (let z = z0; z <= z1; z += 1) {
          set(x, y, z, colour);
        }
      }
    }
  };
  /** On the front of the body. */
  const paint = (x: number, y: number, colour: number) => set(x, y, LAST, colour);

  // The body: a shell with its edges cut off and a step inside each cut.
  const surface = mix(body, WHITE, 0.3);
  const level = (y: number) => (y >= layers ? pale : y === layers - 1 && layers < SIZE ? surface : body);
  const outer = (v: number) => Number(v === 0 || v === LAST);
  const inner = (v: number) => Number(v === 1 || v === LAST - 1);
  for (let x = 0; x < SIZE; x += 1) {
    for (let y = 0; y < SIZE; y += 1) {
      for (let z = 0; z < SIZE; z += 1) {
        const edges = outer(x) + outer(y) + outer(z);
        if (edges === 1 || (edges === 0 && inner(x) + inner(y) + inner(z) > 1)) {
          set(x, y, z, level(y));
        }
      }
    }
  }
  const feet = mix(body, INK, 0.16);
  for (const x of [2, 7]) {
    box(x, x + 2, -1, -1, 2, 4, feet);
    box(x, x + 2, -1, -1, 8, 10, feet);
  }

  const twitch = Number(frame.ear ?? false);
  if (mascot === "cat") {
    for (const left of [true, false]) {
      const column = (x: number, y0: number, y1: number, z0: number, colour: number) => {
        const at = left ? x : LAST - x;
        box(at, at, y0, y1, z0, 8, colour);
      };
      const tip = 14 - (left ? twitch : 0);
      column(1, 11, tip, 7, body);
      column(2, 12, tip, 7, body);
      column(3, 12, 13, 7, body);
      column(4, 12, 12, 7, body);
      column(2, 12, 13, 8, PINK);
      column(3, 12, 12, 8, PINK);
    }
    const side = frame.tail ?? 0;
    box(5, 6, 1, 2, -3, -1, body);
    box(5, 6, 3, 5, -4, -3, body);
    box(5 + side, 6 + side, 6, 8, -4, -3, body);
    box(5 + 2 * side, 6 + 2 * side, 9, 10, -4, -3, CREAM);
  } else if (mascot === "bunny") {
    for (const x of [2, 7]) {
      const bent = x === 2 && twitch > 0;
      const top = bent ? 15 : 17;
      box(x, x + 2, 12, top, 7, 8, body);
      box(x + 1, x + 1, 12, top - 1, 8, 8, PINK);
      if (bent) {
        box(x, x + 2, 14, 15, 9, 10, body);
      } else {
        for (const z of [7, 8]) {
          cut(x, top, z);
          cut(x + 2, top, z);
        }
      }
    }
    box(4, 7, 1, 4, -2, -1, WHITE);
  } else if (mascot === "bear") {
    for (const x of [0, 8]) {
      const top = x === 0 ? 13 - twitch : 13;
      box(x, x + 3, 11, top, 7, 8, body);
      box(x + 1, x + 2, 12, 12, 8, 8, CREAM);
      for (const z of [7, 8]) {
        cut(x, top, z);
        cut(x + 3, top, z);
      }
    }
    box(5, 6, 2, 3, -1, -1, body);
  } else if (mascot === "frog") {
    for (const x of [1, 7]) {
      box(x, x + 3, 11, 14, 8, 11, body);
      for (const z of [8, 11]) {
        cut(x, 14, z);
        cut(x + 3, 14, z);
      }
    }
  } else if (mascot === "chick") {
    box(5, 6, 12, 13, 5, 7, YELLOW);
    box(5, 6, 14, 14, 4, 5, YELLOW);
    for (const x of [-1, SIZE]) {
      box(x, x, 3 + 2 * twitch, 6 + twitch, 4, 8, mix(body, WHITE, 0.25));
    }
  }

  const face = FACES[mood];
  const eyes = frame.eyes ?? (frame.blink && face.eyes === "open" ? "shut" : face.eyes);
  const mouth = frame.mouth ?? face.mouth;
  const open = mouth === "big" || mouth === "o";
  const cheek = mix(body, 0xff4f7e, 0.5);
  if (mascot === "frog") {
    for (const x of [1, 7]) {
      if (eyes === "shut" || eyes === "happy" || eyes === "no") {
        box(x + 1, x + 2, 12, 12, 11, 11, INK);
      } else {
        box(x + 1, x + 2, 12, 13, 11, 11, INK);
        set(x + (eyes === "dizzy" ? 1 : 2), 13, 11, WHITE);
      }
    }
    const lips = mouth === "sad" ? 5 : 6;
    box(3, 8, lips, lips, LAST, LAST, INK);
    for (const x of [2, 9]) {
      paint(x, mouth === "sad" ? 4 : 7, INK);
      paint(x === 2 ? 1 : 10, 5, cheek);
    }
    if (open) {
      box(4, 7, lips - 1, lips - 1, LAST, LAST, RED);
    }
  } else {
    if (mascot === "bear") {
      box(4, 7, 1, 3, SIZE, SIZE, CREAM);
    }
    const shift = eyes === "open" ? (frame.look ?? 0) : 0;
    const lift = eyes === "open" && frame.up ? 1 : 0;
    const winking = mood === "wink" && frame.wink === true && frame.eyes === undefined;
    for (const [x, y, colour] of EYES[eyes]) {
      if (!winking || x < 6) {
        paint(x + shift, y + lift, colour ?? INK);
      }
    }
    if (winking) {
      for (const [x, y] of EYES.happy) {
        if (x > 5) {
          paint(x, y, INK);
        }
      }
    }
    for (const [x, y] of BROWS[mood] ?? []) {
      paint(x, y, INK);
    }
    if (mascot === "chick") {
      box(5, 6, 3, 3, SIZE, SIZE + 1, 0xffb21f);
      box(5, 6, 2, 2, SIZE, SIZE, open ? RED : 0xef8f00);
      if (open) {
        box(5, 6, 1, 1, SIZE, SIZE, 0xef8f00);
      }
    } else if (mascot === "bear") {
      box(5, 6, 3, 3, SIZE + 1, SIZE + 1, INK);
      box(5, 6, 1, 1, SIZE, SIZE, open ? RED : INK);
    } else {
      const nose = mascot !== "cube";
      for (const [x, y, colour] of (nose ? NOSE_MOUTHS : MOUTHS)[mouth]) {
        paint(x, y, colour ?? INK);
      }
      if (nose) {
        box(5, 6, 4, 4, LAST, LAST, 0xff86a0);
      }
      if (mascot === "bunny" && mouth !== "sad") {
        box(5, 6, 2, 2, LAST, LAST, WHITE);
      }
    }
    paint(1, 3, cheek);
    paint(10, 3, cheek);
  }

  if (mood === "worry") {
    box(10, 10, 7, 8, SIZE, SIZE, 0x8fdcff);
  } else if (mood === "cook") {
    box(3, 8, 12, 13, 3, 7, 0xdfe3f2);
    box(2, 9, 14, 16, 2, 8, WHITE);
    for (const x of [2, 9]) {
      for (const z of [2, 8]) {
        for (const y of [14, 15, 16]) {
          cut(x, y, z);
        }
      }
    }
  } else if (mood === "listen") {
    for (const x of [-1, SIZE]) {
      box(x, x, 4, 7, 5, 8, YELLOW);
      box(x, x, 8, 11, 6, 7, 0x2b2a55);
    }
    box(0, LAST, 12, 12, 6, 6, 0x2b2a55);
  }
  return map;
}

/** Everything that tells one frame of one Kubi from another. */
export function frameKey(look: Look, frame: Frame): string {
  return [
    look.mascot, look.app, look.mood, look.layers, look.wash?.app ?? "", look.wash?.rows ?? "",
    frame.eyes ?? "", frame.mouth ?? "", Number(frame.blink ?? false), Number(frame.wink ?? false),
    Number(frame.ear ?? false), frame.tail ?? 0, frame.look ?? 0, Number(frame.up ?? false),
  ].join();
}

/** The six sides: +x, -x, +y, -y, +z, -z. */
export const SIDES = [[1, 0, 0], [-1, 0, 0], [0, 1, 0], [0, -1, 0], [0, 0, 1], [0, 0, -1]] as const;

/** Numbers per visible face in a mesh: x, y, z, side, r, g, b. */
export const FACE_STRIDE = 7;

/** The faces that touch air, with a hint of grain so that blocks stay readable. */
export function buildFaces(voxels: Map<number, Voxel>): Int16Array {
  const out: number[] = [];
  for (const [x, y, z, colour] of voxels.values()) {
    const plain = colour === INK || colour === WHITE;
    const grain = plain ? 1 : 1 + ((((x * 7 + y * 13 + z * 5) % 5) + 5) % 5 - 2) * 0.008;
    const rgb = [16, 8, 0].map((shift) => Math.min(255, Math.round(((colour >> shift) & 255) * grain)));
    SIDES.forEach(([dx, dy, dz], side) => {
      if (!voxels.has(voxelKey(x + dx, y + dy, z + dz))) {
        out.push(x, y, z, side, rgb[0], rgb[1], rgb[2]);
      }
    });
  }
  return Int16Array.from(out);
}
