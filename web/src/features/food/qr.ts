/**
 * QR decoding for the receipt scanner: native BarcodeDetector where the
 * browser has it, otherwise jsQR over a canvas frame (loaded lazily so the
 * main food chunk stays small).
 *
 * A fiscal QR on a receipt photo is small, skewed and often low-contrast, so
 * one pass over the whole picture is not enough: the picture is retried with
 * central crops at sizes jsQR handles well, optionally in grayscale and
 * sharpened. The camera loop rotates the same kind of passes between frames.
 */

export type QrDecoder = (canvas: HTMLCanvasElement) => Promise<string | null>;

interface DetectedBarcode {
  rawValue: string;
}

interface BarcodeDetectorLike {
  detect(source: CanvasImageSource): Promise<DetectedBarcode[]>;
}

interface BarcodeDetectorCtor {
  new (options: { formats: string[] }): BarcodeDetectorLike;
  getSupportedFormats?: () => Promise<string[]>;
}

function nativeDetector(): BarcodeDetectorCtor | null {
  const ctor = (globalThis as unknown as { BarcodeDetector?: BarcodeDetectorCtor }).BarcodeDetector;
  return ctor ?? null;
}

/** Builds a decoder backed by BarcodeDetector or jsQR. */
export async function createQrDecoder(): Promise<QrDecoder> {
  const Native = nativeDetector();
  if (Native) {
    try {
      const formats = Native.getSupportedFormats ? await Native.getSupportedFormats() : ["qr_code"];
      if (formats.includes("qr_code")) {
        const detector = new Native({ formats: ["qr_code"] });
        return async (canvas) => {
          try {
            const found = await detector.detect(canvas);
            for (const code of found) {
              if (code.rawValue) {
                return code.rawValue;
              }
            }
          } catch {
            // Fall through to the next frame.
          }
          return null;
        };
      }
    } catch {
      // Unsupported detector options: use jsQR below.
    }
  }
  const module = await import("jsqr");
  const jsQR = module.default;
  return async (canvas) => {
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    if (!ctx || canvas.width === 0 || canvas.height === 0) {
      return null;
    }
    const image = ctx.getImageData(0, 0, canvas.width, canvas.height);
    return jsQR(image.data, image.width, image.height, { inversionAttempts: "attemptBoth" })?.data ?? null;
  };
}

/** One way to draw a frame before decoding: crop, size and simple filters. */
export interface QrScanPass {
  /** Crop as fractions of the source; omitted scans the whole frame. */
  crop?: { x: number; y: number; width: number; height: number };
  /** Longest side of the drawn frame in pixels. */
  maxSide: number;
  grayscale?: boolean;
  sharpen?: boolean;
}

function centerCrop(fraction: number): NonNullable<QrScanPass["crop"]> {
  const margin = (1 - fraction) / 2;
  return { x: margin, y: margin, width: fraction, height: fraction };
}

/**
 * Passes for a receipt photo, cheapest and most likely first. The full picture
 * covers well-framed photos; the 90 % crop at 512–767 px is what decodes a
 * typical phone photo (jsQR works better after downscaling); smaller crops and
 * filters cover low-contrast or off-center codes.
 */
export const photoQrPasses: readonly QrScanPass[] = [
  { maxSide: 1024 },
  { crop: centerCrop(0.9), maxSide: 767 },
  { crop: centerCrop(0.9), maxSide: 640, grayscale: true },
  { crop: centerCrop(0.9), maxSide: 512, grayscale: true },
  { crop: centerCrop(0.8), maxSide: 767, grayscale: true },
  { crop: centerCrop(0.8), maxSide: 640, sharpen: true },
  { crop: centerCrop(0.7), maxSide: 640, grayscale: true, sharpen: true },
  { crop: centerCrop(0.6), maxSide: 512, grayscale: true, sharpen: true },
  { crop: centerCrop(0.5), maxSide: 512, grayscale: true, sharpen: true },
];

/**
 * Passes for the camera loop. Frames repeat every few ticks so the plain
 * full frame is still tried often, while crops and filters get their turn.
 */
export const cameraQrPasses: readonly QrScanPass[] = [
  { maxSide: 960 },
  { crop: centerCrop(0.8), maxSide: 640, grayscale: true },
  { maxSide: 960 },
  { crop: centerCrop(0.6), maxSide: 512, grayscale: true, sharpen: true },
];

/**
 * Draws one pass into the canvas. Returns false when the source has no size
 * or the canvas has no 2d context (jsdom in tests).
 */
export function drawPass(
  canvas: HTMLCanvasElement,
  source: CanvasImageSource,
  sourceWidth: number,
  sourceHeight: number,
  pass: QrScanPass,
): boolean {
  if (sourceWidth <= 0 || sourceHeight <= 0) {
    return false;
  }
  const crop = pass.crop;
  const sx = crop ? Math.round(sourceWidth * crop.x) : 0;
  const sy = crop ? Math.round(sourceHeight * crop.y) : 0;
  const sw = crop ? Math.max(1, Math.round(sourceWidth * crop.width)) : sourceWidth;
  const sh = crop ? Math.max(1, Math.round(sourceHeight * crop.height)) : sourceHeight;
  const scale = Math.min(1, pass.maxSide / Math.max(sw, sh));
  canvas.width = Math.max(1, Math.round(sw * scale));
  canvas.height = Math.max(1, Math.round(sh * scale));
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) {
    return false;
  }
  ctx.drawImage(source, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
  if (pass.grayscale || pass.sharpen) {
    const image = ctx.getImageData(0, 0, canvas.width, canvas.height);
    if (pass.grayscale) {
      grayscalePixels(image.data);
    }
    if (pass.sharpen) {
      sharpenPixels(image.data, image.width, image.height);
    }
    ctx.putImageData(image, 0, 0);
  }
  return true;
}

/** Draws a video frame or a picture into the canvas at a bounded size. */
export function drawFrame(
  canvas: HTMLCanvasElement,
  source: CanvasImageSource,
  sourceWidth: number,
  sourceHeight: number,
  maxSide = 1024,
): void {
  drawPass(canvas, source, sourceWidth, sourceHeight, { maxSide });
}

/** Tries every pass in order and returns the first decoded QR payload. */
export async function decodeQrFromSource(
  decoder: QrDecoder,
  canvas: HTMLCanvasElement,
  source: CanvasImageSource,
  sourceWidth: number,
  sourceHeight: number,
  passes: readonly QrScanPass[] = photoQrPasses,
): Promise<string | null> {
  for (const pass of passes) {
    if (!drawPass(canvas, source, sourceWidth, sourceHeight, pass)) {
      return null;
    }
    const text = await decoder(canvas);
    if (text) {
      return text;
    }
  }
  return null;
}

/** Converts RGBA pixels to their luma, keeping alpha. */
export function grayscalePixels(data: Uint8ClampedArray): void {
  for (let i = 0; i < data.length; i += 4) {
    const luma = Math.round(0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2]);
    data[i] = luma;
    data[i + 1] = luma;
    data[i + 2] = luma;
  }
}

/** Sharpens RGBA pixels with a 3×3 kernel, keeping alpha and edges intact. */
export function sharpenPixels(data: Uint8ClampedArray, width: number, height: number): void {
  if (width < 3 || height < 3) {
    return;
  }
  const src = new Uint8ClampedArray(data);
  const row = width * 4;
  for (let y = 1; y < height - 1; y++) {
    for (let x = 1; x < width - 1; x++) {
      const i = (y * width + x) * 4;
      for (let c = 0; c < 3; c++) {
        const v = 5 * src[i + c] - src[i + c - 4] - src[i + c + 4] - src[i + c - row] - src[i + c + row];
        data[i + c] = v < 0 ? 0 : v > 255 ? 255 : v;
      }
    }
  }
}
