import { buildFaces, buildVoxels, FACE_STRIDE, frameKey, SIDES, SIZE, type Frame, type Look } from "./voxels";

/**
 * Draws a voxel Kubi on a small canvas. One hidden WebGL context serves every
 * Kubi on the page (browsers allow only a few) and its picture is copied to the
 * 2D canvas of the Kubi, which keeps it without any further work. Without
 * hardware WebGL the same faces are painted back to front in 2D.
 */

/** Position of the body: turns in degrees, moves in voxels. Never a scale. */
export interface Pose {
  yaw?: number;
  nod?: number;
  roll?: number;
  lift?: number;
  dx?: number;
}

/** A flat square in front of Kubi: confetti, steam, stars. */
export interface Bit {
  x: number;
  y: number;
  size: number;
  colour: string;
  alpha?: number;
}

/** The canvas in voxels, wider than the box Kubi takes in the layout. */
export const CANVAS_W = 27;
export const CANVAS_H = 31;
/** Voxels across the layout box. */
export const BOX = 20;
/** From the top of the canvas to the floor under the middle of the body. */
export const FLOOR = 26;

const TILT = 20;
const REST = -24;
const LIGHT = [-0.42, 0.5, 0.62];
const AMBIENT = 0.8;
const DIFFUSE = 0.34;

type Matrix = [number, number, number, number, number, number, number, number, number];

function multiply(a: Matrix, b: Matrix): Matrix {
  const cell = (row: number, column: number) => a[row * 3] * b[column] + a[row * 3 + 1] * b[column + 3] + a[row * 3 + 2] * b[column + 6];
  return [cell(0, 0), cell(0, 1), cell(0, 2), cell(1, 0), cell(1, 1), cell(1, 2), cell(2, 0), cell(2, 1), cell(2, 2)];
}

const rad = (deg: number) => (deg * Math.PI) / 180;
const aroundX = (deg: number): Matrix => [1, 0, 0, 0, Math.cos(rad(deg)), -Math.sin(rad(deg)), 0, Math.sin(rad(deg)), Math.cos(rad(deg))];
const aroundY = (deg: number): Matrix => [Math.cos(rad(deg)), 0, Math.sin(rad(deg)), 0, 1, 0, -Math.sin(rad(deg)), 0, Math.cos(rad(deg))];
const aroundZ = (deg: number): Matrix => [Math.cos(rad(deg)), -Math.sin(rad(deg)), 0, Math.sin(rad(deg)), Math.cos(rad(deg)), 0, 0, 0, 1];

/** Rows are the screen axes: right, up, to the viewer. A pure rotation. */
export function rotationOf(pose: Pose): Matrix {
  const turned = multiply(aroundY(REST + (pose.yaw ?? 0)), aroundX(pose.nod ?? 0));
  return multiply(multiply(aroundX(TILT), aroundZ(pose.roll ?? 0)), turned);
}

interface Mesh {
  faces: Int16Array;
  /** Painter's orders for the 2D fallback, by the octant of the view. */
  sorted: Map<number, Int16Array>;
  buffer: WebGLBuffer | null;
  gl: WebGLRenderingContext | null;
}

const MESH_LIMIT = 60;
const meshes = new Map<string, Mesh>();

function meshOf(look: Look, frame: Frame): Mesh {
  const key = frameKey(look, frame);
  const known = meshes.get(key);
  if (known) {
    // The last used stays longest.
    meshes.delete(key);
    meshes.set(key, known);
    return known;
  }
  const mesh: Mesh = { faces: buildFaces(buildVoxels(look, frame)), sorted: new Map(), buffer: null, gl: null };
  meshes.set(key, mesh);
  if (meshes.size > MESH_LIMIT) {
    const [oldest, old] = meshes.entries().next().value as [string, Mesh];
    old.gl?.deleteBuffer(old.buffer);
    meshes.delete(oldest);
  }
  return mesh;
}

/** Corners of a face around its voxel, by side. */
const QUADS = [
  [[1, 0, 0], [1, 1, 0], [1, 1, 1], [1, 0, 1]],
  [[0, 0, 0], [0, 0, 1], [0, 1, 1], [0, 1, 0]],
  [[0, 1, 0], [0, 1, 1], [1, 1, 1], [1, 1, 0]],
  [[0, 0, 0], [1, 0, 0], [1, 0, 1], [0, 0, 1]],
  [[0, 0, 1], [1, 0, 1], [1, 1, 1], [0, 1, 1]],
  [[0, 0, 0], [0, 1, 0], [1, 1, 0], [1, 0, 0]],
] as const;

const shadeOf = (m: Matrix, side: number): number => {
  const [x, y, z] = SIDES[side];
  const lit = [0, 3, 6].reduce((sum, row, index) => sum + (m[row] * x + m[row + 1] * y + m[row + 2] * z) * LIGHT[index], 0);
  return AMBIENT + DIFFUSE * lit;
};

// --- WebGL ------------------------------------------------------------------

const VERTEX = `
attribute vec3 p; attribute vec4 c;
uniform mat3 m; uniform vec4 v; uniform float s[6];
varying vec3 o;
void main() {
  vec3 q = m * (p - vec3(6.0, 0.0, 6.0));
  gl_Position = vec4(q.x * v.x + v.z, q.y * v.y + v.w, -q.z / 64.0, 1.0);
  o = c.rgb * s[int(c.a * 255.0 + 0.5)];
}`;
const FRAGMENT = "precision mediump float; varying vec3 o; void main() { gl_FragColor = vec4(o, 1.0); }";

interface Stage {
  canvas: HTMLCanvasElement;
  gl: WebGLRenderingContext;
  matrix: WebGLUniformLocation | null;
  view: WebGLUniformLocation | null;
  shades: WebGLUniformLocation | null;
}

/** undefined: not tried yet, null: this device draws in 2D. */
let stage: Stage | null | undefined;

function openStage(): Stage | null {
  const canvas = document.createElement("canvas");
  const gl = canvas.getContext("webgl", {
    alpha: true,
    antialias: true,
    depth: true,
    powerPreference: "low-power",
    // Software WebGL would cost more than the 2D way.
    failIfMajorPerformanceCaveat: true,
  });
  if (!gl) {
    return null;
  }
  const program = gl.createProgram();
  if (!program) {
    return null;
  }
  for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]] as const) {
    const shader = gl.createShader(type);
    if (!shader) {
      return null;
    }
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.bindAttribLocation(program, 0, "p");
  gl.bindAttribLocation(program, 1, "c");
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    return null;
  }
  gl.useProgram(program);
  gl.enable(gl.DEPTH_TEST);
  gl.enable(gl.CULL_FACE);
  gl.enableVertexAttribArray(0);
  gl.enableVertexAttribArray(1);
  return {
    canvas,
    gl,
    matrix: gl.getUniformLocation(program, "m"),
    view: gl.getUniformLocation(program, "v"),
    shades: gl.getUniformLocation(program, "s[0]"),
  };
}

/** Phones take contexts back from pages in the background; the next picture opens a new one. */
function closeStage(): void {
  stage = undefined;
  for (const mesh of meshes.values()) {
    mesh.buffer = null;
    mesh.gl = null;
  }
}

/** Two triangles per face; 8 bytes per corner: x, y, z, padding, r, g, b, side. */
function vertices(faces: Int16Array): ArrayBuffer {
  const count = faces.length / FACE_STRIDE;
  const buffer = new ArrayBuffer(count * 6 * 8);
  const position = new Int8Array(buffer);
  const colour = new Uint8Array(buffer);
  let at = 0;
  for (let i = 0; i < faces.length; i += FACE_STRIDE) {
    const quad = QUADS[faces[i + 3]];
    for (const corner of [0, 1, 2, 0, 2, 3]) {
      position[at] = faces[i] + quad[corner][0];
      position[at + 1] = faces[i + 1] + quad[corner][1];
      position[at + 2] = faces[i + 2] + quad[corner][2];
      colour[at + 4] = faces[i + 4];
      colour[at + 5] = faces[i + 5];
      colour[at + 6] = faces[i + 6];
      colour[at + 7] = faces[i + 3];
      at += 8;
    }
  }
  return buffer;
}

function drawOnStage({ canvas, gl, matrix, view, shades }: Stage, mesh: Mesh, m: Matrix, pose: Pose, unit: number, width: number, height: number): void {
  if (canvas.width < width || canvas.height < height) {
    canvas.width = Math.max(canvas.width, width);
    canvas.height = Math.max(canvas.height, height);
  }
  gl.viewport(0, 0, width, height);
  gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
  if (!mesh.buffer) {
    mesh.buffer = gl.createBuffer();
    mesh.gl = gl;
    gl.bindBuffer(gl.ARRAY_BUFFER, mesh.buffer);
    gl.bufferData(gl.ARRAY_BUFFER, vertices(mesh.faces), gl.STATIC_DRAW);
  } else {
    gl.bindBuffer(gl.ARRAY_BUFFER, mesh.buffer);
  }
  gl.vertexAttribPointer(0, 3, gl.BYTE, false, 8, 0);
  gl.vertexAttribPointer(1, 4, gl.UNSIGNED_BYTE, true, 8, 4);
  gl.uniformMatrix3fv(matrix, false, [m[0], m[3], m[6], m[1], m[4], m[7], m[2], m[5], m[8]]);
  const floor = height - (FLOOR - (pose.lift ?? 0)) * unit;
  gl.uniform4f(view, (2 * unit) / width, (2 * unit) / height, (2 * (pose.dx ?? 0) * unit) / width, (2 * floor) / height - 1);
  gl.uniform1fv(shades, SIDES.map((_, side) => shadeOf(m, side)));
  gl.drawArrays(gl.TRIANGLES, 0, (mesh.faces.length / FACE_STRIDE) * 6);
}

// --- 2D ---------------------------------------------------------------------

function sortedFaces(mesh: Mesh, m: Matrix): Int16Array {
  const signs = [m[6], m[7], m[8]].map((value) => (value >= 0 ? 1 : -1));
  const octant = signs.reduce((sum, sign, index) => sum + (sign > 0 ? 1 << index : 0), 0);
  let sorted = mesh.sorted.get(octant);
  if (!sorted) {
    const { faces } = mesh;
    const order = Array.from({ length: faces.length / FACE_STRIDE }, (_, index) => index * FACE_STRIDE)
      // Sides that look away are never drawn in this octant.
      .filter((i) => SIDES[faces[i + 3]].reduce<number>((sum, value, axis) => sum + value * signs[axis], 0) > 0)
      .sort((a, b) => (faces[a + 2] - faces[b + 2]) * signs[2] || (faces[a + 1] - faces[b + 1]) * signs[1] || (faces[a] - faces[b]) * signs[0]);
    sorted = new Int16Array(order.length * FACE_STRIDE);
    order.forEach((from, index) => sorted?.set(faces.subarray(from, from + FACE_STRIDE), index * FACE_STRIDE));
    mesh.sorted.set(octant, sorted);
  }
  return sorted;
}

function drawFlat(context: CanvasRenderingContext2D, mesh: Mesh, m: Matrix, pose: Pose, unit: number): void {
  const faces = sortedFaces(mesh, m);
  const left = (CANVAS_W / 2 + (pose.dx ?? 0)) * unit;
  const floor = (FLOOR - (pose.lift ?? 0)) * unit;
  const half = SIZE / 2;
  // A face reaches a little under its neighbours, so no gaps shine through.
  const grow = 0.03;
  const corners = QUADS.map((quad) =>
    quad.flatMap(([x, y, z], index) => {
      const across = quad[(index + 2) % 4];
      const [px, py, pz] = [x + (x - across[0]) * grow, y + (y - across[1]) * grow, z + (z - across[2]) * grow];
      return [unit * (m[0] * px + m[1] * py + m[2] * pz), -unit * (m[3] * px + m[4] * py + m[5] * pz)];
    }),
  );
  const shades = SIDES.map((_, side) => shadeOf(m, side));
  let last = -1;
  for (let i = 0; i < faces.length; i += FACE_STRIDE) {
    const side = faces[i + 3];
    const shade = shades[side];
    const r = Math.min(255, faces[i + 4] * shade) | 0;
    const g = Math.min(255, faces[i + 5] * shade) | 0;
    const b = Math.min(255, faces[i + 6] * shade) | 0;
    const colour = (r << 16) | (g << 8) | b;
    if (colour !== last) {
      if (last >= 0) {
        context.fill();
      }
      context.beginPath();
      context.fillStyle = `rgb(${r},${g},${b})`;
      last = colour;
    }
    const x = faces[i] - half;
    const y = faces[i + 1];
    const z = faces[i + 2] - half;
    const px = left + unit * (m[0] * x + m[1] * y + m[2] * z);
    const py = floor - unit * (m[3] * x + m[4] * y + m[5] * z);
    const quad = corners[side];
    context.moveTo(px + quad[0], py + quad[1]);
    context.lineTo(px + quad[2], py + quad[3]);
    context.lineTo(px + quad[4], py + quad[5]);
    context.lineTo(px + quad[6], py + quad[7]);
    context.closePath();
  }
  context.fill();
}

export interface Scene {
  look: Look;
  frame: Frame;
  pose: Pose;
  bits?: Bit[];
  shadow: boolean;
}

/** Whether this environment can draw at all (jsdom cannot). */
export function canDraw(): boolean {
  return typeof CanvasRenderingContext2D === "function";
}

/** Draws one picture; the canvas is `CANVAS_W` × `CANVAS_H` voxels. */
export function paintKubi(context: CanvasRenderingContext2D, scene: Scene): void {
  const { width, height } = context.canvas;
  const { look, frame, pose, bits, shadow } = scene;
  const unit = width / CANVAS_W;
  const lift = pose.lift ?? 0;
  context.clearRect(0, 0, width, height);
  if (shadow) {
    const size = 1 - Math.min(0.45, lift * 0.05);
    context.fillStyle = "rgba(10,12,40,.16)";
    context.beginPath();
    context.ellipse(width / 2, (FLOOR + 1) * unit, 8.4 * unit * size, 3 * unit * size, 0, 0, 2 * Math.PI);
    context.fill();
  }
  const mesh = meshOf(look, frame);
  const matrix = rotationOf(pose);
  if (stage?.gl.isContextLost()) {
    closeStage();
  }
  if (stage === undefined) {
    stage = openStage();
  }
  if (stage) {
    drawOnStage(stage, mesh, matrix, pose, unit, width, height);
    context.drawImage(stage.canvas, 0, stage.canvas.height - height, width, height, 0, 0, width, height);
  } else {
    drawFlat(context, mesh, matrix, pose, unit);
  }
  for (const bit of bits ?? []) {
    context.globalAlpha = bit.alpha ?? 1;
    context.fillStyle = bit.colour;
    const side = Math.max(1, Math.round(bit.size * unit));
    context.fillRect(Math.round((CANVAS_W / 2 + bit.x) * unit), Math.round((FLOOR - bit.y) * unit), side, side);
  }
  context.globalAlpha = 1;
}
