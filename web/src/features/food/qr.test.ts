import { describe, expect, it } from "vitest";

import { cameraQrPasses, grayscalePixels, photoQrPasses, sharpenPixels } from "./qr";

describe("grayscalePixels", () => {
  it("maps colors to luma and keeps alpha", () => {
    const data = new Uint8ClampedArray([
      255, 0, 0, 10,
      0, 255, 0, 20,
      0, 0, 255, 30,
      255, 255, 255, 40,
    ]);
    grayscalePixels(data);
    expect(Array.from(data)).toEqual([
      76, 76, 76, 10,
      150, 150, 150, 20,
      29, 29, 29, 30,
      255, 255, 255, 40,
    ]);
  });
});

describe("sharpenPixels", () => {
  it("leaves a flat image unchanged", () => {
    const data = new Uint8ClampedArray(3 * 3 * 4).fill(120);
    for (let i = 3; i < data.length; i += 4) {
      data[i] = 255;
    }
    const before = Array.from(data);
    sharpenPixels(data, 3, 3);
    expect(Array.from(data)).toEqual(before);
  });

  it("boosts contrast around a pixel and keeps the border", () => {
    const width = 3;
    const height = 3;
    const data = new Uint8ClampedArray(width * height * 4);
    for (let i = 3; i < data.length; i += 4) {
      data[i] = 255;
    }
    const center = (1 * width + 1) * 4;
    data[center] = 100;
    data[center + 1] = 100;
    data[center + 2] = 100;
    sharpenPixels(data, width, height);
    expect(data[center]).toBe(255);
    expect(data[center + 3]).toBe(255);
    expect(data[0]).toBe(0);
  });

  it("ignores frames too small for a 3x3 kernel", () => {
    const data = new Uint8ClampedArray([10, 20, 30, 255, 40, 50, 60, 255]);
    const before = Array.from(data);
    sharpenPixels(data, 2, 1);
    expect(Array.from(data)).toEqual(before);
  });
});

describe("QR scan passes", () => {
  it("tries the full photo first, then central crops with filters", () => {
    expect(photoQrPasses[0]).toEqual({ maxSide: 1024 });
    expect(photoQrPasses.some((pass) => pass.crop?.width === 0.9 && pass.maxSide === 767)).toBe(true);
    expect(photoQrPasses.some((pass) => pass.grayscale)).toBe(true);
    expect(photoQrPasses.some((pass) => pass.sharpen)).toBe(true);
  });

  it("keeps every pass bounded and centered", () => {
    for (const pass of [...photoQrPasses, ...cameraQrPasses]) {
      expect(pass.maxSide).toBeLessThanOrEqual(1024);
      if (pass.crop) {
        const { x, y, width, height } = pass.crop;
        expect(width).toBe(height);
        expect(x).toBeCloseTo(y);
        expect(width).toBeGreaterThanOrEqual(0.5);
        expect(x + width).toBeLessThanOrEqual(1);
        // Equal margins on both sides: 2x + width = 1.
        expect(2 * x + width).toBeCloseTo(1);
      }
    }
  });

  it("tries a higher-resolution full camera frame and a filtered crop", () => {
    expect(cameraQrPasses[0]).toEqual({ maxSide: 960 });
    expect(cameraQrPasses.some((pass) => pass.crop !== undefined && pass.grayscale)).toBe(true);
  });
});
