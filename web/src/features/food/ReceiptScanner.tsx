import { useCallback, useEffect, useRef, useState } from "react";

import type { FoodReceiptItem, FoodReceiptParse } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { useApplyFoodReceipt, useParseFoodReceipt } from "./data";
import { UnitField, parseQtyInput } from "./IngredientField";
import { cameraQrPasses, createQrDecoder, decodeQrFromSource, drawPass, type QrDecoder } from "./qr";

type Stage = "scan" | "parsing" | "review" | "applying";

interface ReviewRow {
  ingredientId: string;
  name: string;
  rawName: string;
  qty: string;
  unit: string;
  selected: boolean;
}

const UNIT_CODES: ReadonlyArray<string> = ["pcs", "g", "kg", "ml", "l"];

function rowsFromResult(result: FoodReceiptParse): ReviewRow[] {
  return result.items.map((item: FoodReceiptItem) => ({
    ingredientId: item.ingredient_id,
    name: item.name,
    rawName: item.raw_name,
    qty: String(item.qty),
    unit: UNIT_CODES.includes(item.unit) ? item.unit : item.unit || "pcs",
    selected: true,
  }));
}

/**
 * «Сканировать чек»: camera + photo + manual QR payload → server parses the
 * receipt via public OFD portals → review basic products → add to «Дома».
 */
export function ReceiptScanner({ workspaceId, onClose }: { workspaceId: string; onClose: () => void }) {
  const host = useHost();
  const parse = useParseFoodReceipt();
  const apply = useApplyFoodReceipt();
  const [stage, setStage] = useState<Stage>("scan");
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<FoodReceiptParse | null>(null);
  const [rows, setRows] = useState<ReviewRow[]>([]);
  const [manual, setManual] = useState("");
  const [cameraAttempt, setCameraAttempt] = useState(0);
  const [cameraOn, setCameraOn] = useState(false);
  const [cameraError, setCameraError] = useState<string | null>(null);
  const videoRef = useRef<HTMLVideoElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const scannedRef = useRef(false);
  const decoderRef = useRef<QrDecoder | null>(null);
  const handleQrRef = useRef<(qr: string) => void>(() => {});

  const stopCamera = useCallback(() => {
    for (const track of streamRef.current?.getTracks() ?? []) {
      track.stop();
    }
    streamRef.current = null;
    if (videoRef.current) {
      videoRef.current.srcObject = null;
    }
    setCameraOn(false);
  }, []);

  const parseQr = useCallback(
    async (qr: string) => {
      const payload = qr.trim();
      if (payload === "") {
        setError("QR-код пуст.");
        return;
      }
      stopCamera();
      scannedRef.current = true;
      setStage("parsing");
      setError(null);
      try {
        const parsed = await parse.mutateAsync({
          params: { path: { id: workspaceId } },
          body: { qr: payload },
        });
        host.haptic("success");
        setResult(parsed);
        setRows(rowsFromResult(parsed));
        setStage("review");
      } catch (cause) {
        host.haptic("error");
        setError(describeApiError(cause));
        scannedRef.current = false;
        setStage("scan");
        setCameraAttempt((n) => n + 1);
      }
    },
    [host, parse, stopCamera, workspaceId],
  );
  handleQrRef.current = (qr: string) => void parseQr(qr);

  // Camera scanner: starts on open (and after a retry), stops on unmount.
  useEffect(() => {
    let cancelled = false;
    let timer = 0;
    scannedRef.current = false;
    setCameraError(null);

    async function startCamera() {
      const media = typeof navigator !== "undefined" ? navigator.mediaDevices : undefined;
      if (!media || typeof media.getUserMedia !== "function") {
        setCameraError("Камера недоступна в этом браузере. Выберите фото чека или вставьте содержимое QR вручную.");
        return;
      }
      try {
        const stream = await media.getUserMedia({ video: { facingMode: { ideal: "environment" } }, audio: false });
        if (cancelled) {
          for (const track of stream.getTracks()) {
            track.stop();
          }
          return;
        }
        streamRef.current = stream;
        const video = videoRef.current;
        if (video) {
          video.srcObject = stream;
          await video.play().catch(() => undefined);
        }
        setCameraOn(true);
        void scanLoop();
      } catch {
        if (!cancelled) {
          setCameraError("Не удалось включить камеру. Разрешите доступ или выберите фото чека.");
        }
      }
    }

    async function scanLoop() {
      if (!decoderRef.current) {
        try {
          decoderRef.current = await createQrDecoder();
        } catch {
          if (!cancelled) {
            setCameraError("Не удалось подготовить распознавание QR. Выберите фото чека или вставьте строку QR вручную.");
          }
          return;
        }
      }
      const decoder = decoderRef.current;
      const canvas = document.createElement("canvas");
      let passIndex = 0;
      const tick = async () => {
        if (cancelled || scannedRef.current) {
          return;
        }
        const video = videoRef.current;
        if (video && video.readyState >= 2 && video.videoWidth > 0) {
          // Rotate passes between ticks: a higher-resolution full frame, then
          // center crops with filters for a small or skewed QR.
          const pass = cameraQrPasses[passIndex % cameraQrPasses.length];
          passIndex++;
          if (drawPass(canvas, video, video.videoWidth, video.videoHeight, pass)) {
            const text = await decoder(canvas);
            if (text) {
              scannedRef.current = true;
              handleQrRef.current(text);
              return;
            }
          }
        }
        timer = window.setTimeout(() => void tick(), 250);
      };
      void tick();
    }

    void startCamera();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
      stopCamera();
    };
  }, [cameraAttempt, stopCamera]);

  async function handleFile(file: File | undefined) {
    if (!file) {
      return;
    }
    setError(null);
    stopCamera();
    try {
      if (!decoderRef.current) {
        decoderRef.current = await createQrDecoder();
      }
      const decoder = decoderRef.current;
      const image = new Image();
      const url = URL.createObjectURL(file);
      try {
        await new Promise<void>((resolve, reject) => {
          image.onload = () => resolve();
          image.onerror = () => reject(new Error("image"));
          image.src = url;
        });
      } finally {
        URL.revokeObjectURL(url);
      }
      const canvas = document.createElement("canvas");
      const text = await decodeQrFromSource(decoder, canvas, image, image.naturalWidth, image.naturalHeight);
      if (!text) {
        setError("На фото не нашёлся QR-код. Попробуйте снять чек ближе и ровнее.");
        return;
      }
      void parseQr(text);
    } catch {
      setError("Не удалось прочитать фото. Попробуйте другое.");
    }
  }

  function toggleRow(index: number, selected: boolean) {
    setRows((current) => current.map((row, i) => (i === index ? { ...row, selected } : row)));
  }

  function patchRow(index: number, patch: Partial<ReviewRow>) {
    setRows((current) => current.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  }

  async function submit() {
    const selected = rows.filter((row) => row.selected);
    if (selected.length === 0) {
      await host.showAlert("Выберите хотя бы один продукт.");
      return;
    }
    const items = [];
    for (const row of selected) {
      const qty = parseQtyInput(row.qty);
      if (qty === undefined || Number.isNaN(qty)) {
        await host.showAlert(`Укажите количество для «${row.name}».`);
        return;
      }
      items.push({ ingredient_id: row.ingredientId, qty, unit: row.unit });
    }
    setStage("applying");
    setError(null);
    try {
      const saved = await apply.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { items },
      });
      host.haptic("success");
      pushToast(`Добавлено в «Дома»: ${saved.saved}.`);
      onClose();
    } catch (cause) {
      host.haptic("error");
      setError(describeApiError(cause));
      setStage("review");
    }
  }

  function scanAnother() {
    setResult(null);
    setRows([]);
    setError(null);
    setStage("scan");
    scannedRef.current = false;
    setCameraAttempt((n) => n + 1);
  }

  const selectedCount = rows.filter((row) => row.selected).length;
  const busy = stage === "parsing" || stage === "applying";

  return (
    <Sheet title="Скан чека" onClose={onClose} swipeGuard="header">
      <div className="food-receipt">
        {error !== null && (
          <Notice tone="error">
            <span>{error}</span>
          </Notice>
        )}

        {stage === "scan" && (
          <>
            <p className="page__state">
              Наведите камеру на QR-код фискального чека (Россия или Казахстан). В «Дома» попадут только базовые продукты для готовки.
            </p>
            <div className="food-receipt__camera">
              <video ref={videoRef} className="food-receipt__video" muted playsInline aria-label="Камера для сканирования QR чека" />
              {!cameraOn && (
                <div className="food-receipt__camera-hint">
                  {cameraError ?? "Включаю камеру…"}
                </div>
              )}
            </div>
            {cameraError !== null && (
              <Button size="s" onClick={() => setCameraAttempt((n) => n + 1)}>
                Включить камеру
              </Button>
            )}
            <input
              ref={fileRef}
              type="file"
              accept="image/*"
              capture="environment"
              className="food-receipt__file"
              aria-label="Фото чека"
              onChange={(event) => void handleFile(event.target.files?.[0]).finally(() => {
                if (fileRef.current) {
                  fileRef.current.value = "";
                }
              })}
            />
            <Button size="s" onClick={() => fileRef.current?.click()}>
              Фото чека
            </Button>
            <div className="food-receipt__manual">
              <TextField
                label="Или вставьте содержимое QR"
                value={manual}
                placeholder="t=…&s=…&fn=…&i=…&fp=…&n=1"
                onChange={(event) => setManual(event.target.value)}
              />
              <Button size="s" disabled={manual.trim() === "" || busy} onClick={() => void parseQr(manual)}>
                Разобрать
              </Button>
            </div>
          </>
        )}

        {stage === "parsing" && (
          <p className="page__state" role="status">
            Читаю чек и проверяю продукты…
          </p>
        )}

        {(stage === "review" || stage === "applying") && result !== null && (
          <>
            {(result.merchant !== "" || result.date !== "") && (
              <p className="food-receipt__meta">
                {[result.merchant, result.date, result.total !== null ? `${result.total} ₽` : null].filter((part) => part).join(" · ")}
              </p>
            )}
            {rows.length === 0 ? (
              <Notice title="Базовых продуктов не нашлось">
                <span>В чеке нет продуктов из справочника для готовки (или они отфильтрованы как сладости, напитки и бытовое). Пропущено позиций: {result.skipped}.</span>
              </Notice>
            ) : (
              <>
                <p className="page__state">
                  Отметьте, что добавить в «Дома». Пропущено позиций: {result.skipped}.
                </p>
                <ul className="card-list food-receipt__list" aria-label="Продукты из чека">
                  {rows.map((row, index) => (
                    <li key={`${row.ingredientId}-${index}`} className="card food-receipt__row">
                      <div className="food-receipt__rowhead">
                        <Checkbox
                          checked={row.selected}
                          onCheckedChange={(checked) => toggleRow(index, checked)}
                          aria-label={`Добавить: ${row.name}`}
                        />
                        <span className="food-receipt__name">
                          {row.name}
                          {row.rawName !== row.name && <span className="food-receipt__raw"> · в чеке: {row.rawName}</span>}
                        </span>
                      </div>
                      {row.selected && (
                        <div className="food-receipt__rowfields">
                          <TextField
                            label="Количество"
                            inputMode="decimal"
                            value={row.qty}
                            onChange={(event) => patchRow(index, { qty: event.target.value })}
                          />
                          <UnitField label="Единица" value={row.unit} onChange={(unit) => patchRow(index, { unit })} />
                        </div>
                      )}
                    </li>
                  ))}
                </ul>
                <div className="food-dialog__actions">
                  <Button
                    variant="primary"
                    loading={stage === "applying"}
                    disabled={selectedCount === 0 || busy}
                    onClick={() => void submit()}
                  >
                    Добавить в «Дома» ({selectedCount})
                  </Button>
                  <Button disabled={busy} onClick={scanAnother}>
                    Сканировать другой
                  </Button>
                </div>
              </>
            )}
            {rows.length === 0 && (
              <div className="food-dialog__actions">
                <Button onClick={scanAnother}>Сканировать другой</Button>
              </div>
            )}
          </>
        )}
      </div>
    </Sheet>
  );
}
