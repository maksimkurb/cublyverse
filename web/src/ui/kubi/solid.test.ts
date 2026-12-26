import { describe, expect, it } from "vitest";

import { createSolid, faceMatrix, faceVisible, turnAngle } from "./solid";

const look = { colour: "#cf3a1c", top: "#ff8a63", side: "#96240c", emptyTop: "#fff6dc", emptySide: "#e09a14", full: false, level: 70 };

describe("the turning cube", () => {
  it("matches the drawing at rest", () => {
    faceMatrix(0).forEach((value, index) => expect(value).toBeCloseTo([1, 0, 0, 1, 0, 0][index]));
    expect([0, 90, 180, 270].map((deg) => faceVisible((deg * Math.PI) / 180))).toEqual([true, true, false, false]);
  });

  it("starts and ends at rest after exactly one turn", () => {
    expect(turnAngle(0)).toBeCloseTo(0);
    expect(turnAngle(1)).toBeCloseTo(2 * Math.PI);
  });

  it("shows the face only on the side that looks at the viewer", () => {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    const face = document.createElementNS("http://www.w3.org/2000/svg", "g");
    const solid = createSolid(svg, look, face);
    const front = () => svg.querySelector(".kb-face")?.parentElement?.getAttribute("display");
    solid.draw(0);
    expect(front()).toBe("inline");
    solid.draw(Math.PI);
    expect(front()).toBe("none");
    solid.remove();
    expect(svg.childElementCount).toBe(0);
  });
});
