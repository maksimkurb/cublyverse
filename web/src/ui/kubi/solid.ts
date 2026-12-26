/**
 * Kubi as a real turning cube. The flat drawing is an oblique view of a cube:
 * a square front with its depth going up and to the right. That view is linear,
 * so a cube turned by any angle is a few squares under affine transforms, and
 * a quarter turn lands exactly on the drawing at rest.
 */

export interface KubiLook {
  colour: string;
  top: string;
  side: string;
  emptyTop: string;
  emptySide: string;
  full: boolean;
  /** Y of the level on the front face; 112 is empty. */
  level: number;
}

const NS = "http://www.w3.org/2000/svg";
const HALF = 42;
const RADIUS = 20;
/** Screen shift of one unit of depth. */
const DX = 20 / 84;
const DY = 16 / 84;
/** The centre of the cube on the screen. */
const CX = 60;
const CY = 62;

type Point = [number, number];

const project = (x: number, y: number, z: number): Point => [CX + x + DX * z, CY + y - DY * z];

/** Transform of a front face drawn at rest to the same face turned by `angle`. */
export function faceMatrix(angle: number): number[] {
  const nx = Math.sin(angle);
  const nz = -Math.cos(angle);
  const a = Math.cos(angle) + DX * Math.sin(angle);
  const b = -DY * Math.sin(angle);
  return [a, b, 0, 1, CX + HALF * (nx + DX * nz) - a * 50, CY - 70 - HALF * DY * nz - b * 50];
}

/** Whether a side turned by `angle` faces the viewer. */
export function faceVisible(angle: number): boolean {
  return Math.sin(angle) * DX + Math.cos(angle) > 1e-6;
}

function hull(points: Point[]): Point[] {
  const sorted = [...points].sort((p, q) => p[0] - q[0] || p[1] - q[1]);
  const cross = (o: Point, p: Point, q: Point) => (p[0] - o[0]) * (q[1] - o[1]) - (p[1] - o[1]) * (q[0] - o[0]);
  const chain = (list: Point[]) => {
    const out: Point[] = [];
    for (const point of list) {
      while (out.length > 1 && cross(out[out.length - 2], out[out.length - 1], point) <= 0) {
        out.pop();
      }
      out.push(point);
    }
    return out.slice(0, -1);
  };
  return [...chain(sorted), ...chain(sorted.reverse())];
}

const path = (points: Point[]) => `M${points.map(([x, y]) => `${x.toFixed(2)} ${y.toFixed(2)}`).join("L")}Z`;

/** Rounded outline of the cube turned by `angle`. */
function outline(angle: number): string {
  const c = Math.cos(angle);
  const s = Math.sin(angle);
  // At rest the edges are round across the front and sharp along the depth.
  const insetX = RADIUS * c * c;
  const insetZ = RADIUS * s * s;
  const points: Point[] = [];
  for (const u of [-HALF + insetX, HALF - insetX]) {
    for (const w of [-HALF + insetZ, HALF - insetZ]) {
      for (const v of [-HALF + RADIUS, HALF - RADIUS]) {
        const [x, y] = project(u * c - w * s, v, u * s + w * c);
        for (let i = 0; i < 24; i += 1) {
          const at = (i * Math.PI) / 12;
          points.push([x + RADIUS * Math.cos(at), y + RADIUS * Math.sin(at)]);
        }
      }
    }
  }
  return path(hull(points));
}

function mixColour(from: string, to: string, t: number): string {
  const read = (hex: string) => {
    const digits = hex.length === 4 ? [...hex.slice(1)].map((d) => d + d).join("") : hex.slice(1);
    return [0, 2, 4].map((at) => parseInt(digits.slice(at, at + 2), 16));
  };
  const target = read(to);
  return `rgb(${read(from).map((value, i) => Math.round(value + (target[i] - value) * t)).join(" ")})`;
}

function add(parent: Element, name: string, attributes: Record<string, string | number> = {}): SVGElement {
  const node = document.createElementNS(NS, name);
  for (const [key, value] of Object.entries(attributes)) {
    node.setAttribute(key, String(value));
  }
  parent.append(node);
  return node;
}

let serial = 0;

export interface Solid {
  draw: (angle: number) => void;
  remove: () => void;
}

/** Puts a turnable cube into `parent`; `face` is cloned onto its front. */
export function createSolid(parent: Element, look: KubiLook, face: Element | null): Solid {
  serial += 1;
  const bodyClip = `kbso${serial}`;
  const plateClip = `kbsp${serial}`;
  const root = add(parent, "g", { class: "kb-solid" });
  const silhouette = add(add(root, "clipPath", { id: bodyClip }), "path");
  add(add(root, "clipPath", { id: plateClip }), "rect", { x: 8, y: 28, width: 84, height: 84, rx: RADIUS });
  const body = add(root, "g", { "clip-path": `url(#${bodyClip})` });
  add(body, "rect", { x: -40, y: -40, width: 200, height: 200, fill: look.full ? look.side : look.emptySide });
  const walls = [0, 1, 2, 3].map(() =>
    add(body, "rect", { x: 8, y: look.level, width: 84, height: 100, fill: look.side }),
  );
  const lidColour = look.full ? look.top : look.emptyTop;
  const lid = add(body, "path", { fill: lidColour, stroke: lidColour, "stroke-width": 6, "stroke-linejoin": "round" });
  const plates = [0, 1, 2, 3].map((index) => {
    const plate = add(body, "g");
    const inner = add(plate, "g", { "clip-path": `url(#${plateClip})` });
    const blank = add(inner, "rect", { x: 8, y: 28, width: 84, height: 84 });
    const paint = add(inner, "rect", { x: 8, y: look.level, width: 84, height: 100 });
    const edge = add(inner, "rect", { x: 8, y: look.level, width: 84, height: look.full || look.level >= 112 ? 0 : 5 });
    if (index === 0 && face) {
      const copy = face.cloneNode(true) as Element;
      copy.setAttribute("class", "kb-face");
      plate.append(copy);
    }
    return { plate, blank, paint, edge };
  });

  return {
    draw(angle) {
      silhouette.setAttribute("d", outline(angle));
      const c = Math.cos(angle);
      const s = Math.sin(angle);
      const corners: Point[] = [
        [-HALF, -HALF],
        [HALF, -HALF],
        [HALF, HALF],
        [-HALF, HALF],
      ].map(([u, w]) => project(u * c - w * s, -HALF, u * s + w * c));
      lid.setAttribute("d", path(corners));
      plates.forEach(({ plate, blank, paint, edge }, index) => {
        const at = angle + (index * Math.PI) / 2;
        const shown = faceVisible(at) ? "inline" : "none";
        const matrix = `matrix(${faceMatrix(at)
          .map((value) => value.toFixed(4))
          .join(" ")})`;
        // The front is lit, a side is as dark as the drawn side.
        const light = Math.max(0, Math.cos(at));
        walls[index].setAttribute("display", shown);
        walls[index].setAttribute("transform", matrix);
        plate.setAttribute("display", shown);
        plate.setAttribute("transform", matrix);
        blank.setAttribute("fill", mixColour(look.full ? look.side : look.emptySide, "#ffffff", light));
        paint.setAttribute("fill", mixColour(look.side, look.colour, light));
        edge.setAttribute("fill", mixColour(look.side, look.top, light));
      });
    },
    remove: () => root.remove(),
  };
}

/** One full turn: a small wind-up, a fast middle and a soft overshoot. */
export function turnAngle(progress: number): number {
  const wind = -0.22 * Math.sin(Math.PI * Math.min(1, progress / 0.16));
  if (progress <= 0.16) {
    return wind;
  }
  const t = (progress - 0.16) / 0.84;
  const c1 = 0.9;
  // easeInOut blended into easeOutBack.
  const smooth = t * t * (3 - 2 * t);
  const back = 1 + (c1 + 1) * (t - 1) ** 3 + c1 * (t - 1) ** 2;
  return 2 * Math.PI * (smooth * (1 - t) + back * t);
}
