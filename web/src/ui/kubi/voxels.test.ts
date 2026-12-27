import { describe, expect, it } from "vitest";

import { rotationOf, type Pose } from "./painter";
import { MOOD_MOVES, REACTIONS, TUMBLE } from "./poses";
import { buildFaces, buildVoxels, FACE_STRIDE, frameKey, KUBI_COLOURS, MASCOTS, voxelKey, type Look } from "./voxels";

const look: Look = { mascot: "cat", app: "food", mood: "calm", layers: 6 };

describe("voxel Kubi", () => {
  it("builds every shape with every mood on whole voxels", () => {
    for (const mascot of MASCOTS) {
      for (const mood of Object.keys(MOOD_MOVES) as Look["mood"][]) {
        const voxels = buildVoxels({ ...look, mascot, mood });
        expect(voxels.size).toBeGreaterThan(500);
        for (const [x, y, z] of voxels.values()) {
          expect([x, y, z].every(Number.isInteger)).toBe(true);
        }
      }
    }
  });

  it("shows the level by layers", () => {
    const { body, pale } = KUBI_COLOURS.food;
    const back = (layers: number, y: number) => buildVoxels({ ...look, mascot: "cube", layers }).get(voxelKey(8, y, 0))?.[3];
    expect([back(6, 3), back(6, 8)]).toEqual([body, pale]);
    expect(back(12, 10)).toBe(body);
    expect(back(0, 1)).toBe(pale);
  });

  it("keeps only the faces that touch air", () => {
    const faces = buildFaces(new Map([[voxelKey(0, 0, 0), [0, 0, 0, 0]], [voxelKey(1, 0, 0), [1, 0, 0, 0]]]));
    expect(faces.length / FACE_STRIDE).toBe(10);
  });

  it("tells frames apart only by what is drawn", () => {
    expect(frameKey(look, {})).toBe(frameKey(look, { blink: false, tail: 0 }));
    expect(frameKey(look, {})).not.toBe(frameKey(look, { blink: true }));
  });
});

describe("Kubi moves", () => {
  it("never deform the body: every pose is a pure rotation", () => {
    for (const move of [...Object.values(REACTIONS), ...Object.values(MOOD_MOVES), TUMBLE]) {
      for (const t of [0, 0.13, 0.5, 0.77, 1]) {
        const m = rotationOf(move.at(t).pose ?? {});
        for (const [a, b] of [[0, 0], [1, 1], [2, 2], [0, 1], [0, 2], [1, 2]]) {
          const dot = m[a * 3] * m[b * 3] + m[a * 3 + 1] * m[b * 3 + 1] + m[a * 3 + 2] * m[b * 3 + 2];
          expect(dot).toBeCloseTo(a === b ? 1 : 0);
        }
      }
    }
  });

  it("end where they are at rest", () => {
    const rest = rotationOf({});
    for (const [name, move] of Object.entries({ ...REACTIONS, ...MOOD_MOVES, tumble: TUMBLE })) {
      const pose: Partial<Pose> = move.at(1).pose ?? {};
      rotationOf(pose).forEach((value, index) => expect(value, name).toBeCloseTo(rest[index]));
      expect(pose.lift ?? 0, name).toBeCloseTo(0);
      expect(pose.dx ?? 0, name).toBeCloseTo(0);
    }
  });
});
