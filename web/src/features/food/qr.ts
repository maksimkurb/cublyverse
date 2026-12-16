/**
 * QR decoding for the receipt scanner: native BarcodeDetector where the
 * browser has it, otherwise jsQR over a canvas frame (loaded lazily so the
 * main food chunk stays small).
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

/** Draws a video frame or a picture into the canvas at a bounded size. */
export function drawFrame(
  canvas: HTMLCanvasElement,
  source: CanvasImageSource,
  sourceWidth: number,
  sourceHeight: number,
  maxSide = 1024,
): void {
  if (sourceWidth <= 0 || sourceHeight <= 0) {
    return;
  }
  const scale = Math.min(1, maxSide / Math.max(sourceWidth, sourceHeight));
  canvas.width = Math.max(1, Math.round(sourceWidth * scale));
  canvas.height = Math.max(1, Math.round(sourceHeight * scale));
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) {
    return;
  }
  ctx.drawImage(source, 0, 0, canvas.width, canvas.height);
}
