import { useCallback, useEffect, useRef, useState } from "react";

import {
  buildGrammar,
  buildReport,
  COOK_PHRASES,
  detectPlatform,
  matchPhrase,
  median,
  type Verdict,
} from "./cookLab";

/*
 * Temporary F0-1 prototype (docs/food/checks/F0-1.md). Reachable only on the
 * dev server at /app/lab/cook; App.tsx guards the import with
 * import.meta.env.DEV, so none of this reaches the production bundle.
 */

const VAD_ASSET_BASE = "https://cdn.jsdelivr.net/npm/@ricky0123/vad-web@0.0.31/dist/";
const ORT_WASM_BASE = "https://cdn.jsdelivr.net/npm/onnxruntime-web@1.31.1/dist/";
const DEFAULT_MODEL_URL = `${window.location.origin}/app/lab-models/vosk-model-small-ru.tar.gz`;

const box: React.CSSProperties = { border: "2px solid currentColor", borderRadius: 12, padding: 12, margin: "12px 0" };
const mono: React.CSSProperties = { fontFamily: "monospace", fontSize: 13, whiteSpace: "pre-wrap" };

function Block({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section style={box}>
      <h2 style={{ margin: "0 0 8px", fontSize: 16 }}>{title}</h2>
      {children}
    </section>
  );
}

function Row({ children }: { children: React.ReactNode }) {
  return <div style={{ display: "flex", gap: 8, flexWrap: "wrap", margin: "6px 0", alignItems: "center" }}>{children}</div>;
}

function Verdicts({ label, value, onChange }: { label: string; value: Verdict; onChange: (v: Verdict) => void }) {
  return (
    <Row>
      <span>{label}:</span>
      {(["yes", "no"] as const).map((v) => (
        <button key={v} className="cv-btn cv-btn--s" aria-pressed={value === v} onClick={() => onChange(v)}>
          {v === "yes" ? "Да" : "Нет"}
          {value === v ? " ✓" : ""}
        </button>
      ))}
    </Row>
  );
}

/* ---------- wake lock ---------- */

function WakeLockBlock({ onResult }: { onResult: (r: { supported: boolean; acquired: boolean; releasedOnHide: boolean | null; reacquired: boolean | null }) => void }) {
  const supported = typeof navigator !== "undefined" && "wakeLock" in navigator;
  const [log, setLog] = useState<string[]>([]);
  const [held, setHeld] = useState(false);
  const [acquired, setAcquired] = useState(false);
  const [releasedOnHide, setReleasedOnHide] = useState<boolean | null>(null);
  const [reacquired, setReacquired] = useState<boolean | null>(null);
  const sentinel = useRef<WakeLockSentinel | null>(null);
  const want = useRef(false);
  const hidden = useRef(false);

  const note = useCallback((line: string) => setLog((l) => [...l.slice(-14), `${new Date().toLocaleTimeString()} ${line}`]), []);

  const acquire = useCallback(async (): Promise<boolean> => {
    try {
      const s = await navigator.wakeLock.request("screen");
      sentinel.current = s;
      s.addEventListener("release", () => {
        note("событие release");
        setHeld(false);
        if (hidden.current) {
          setReleasedOnHide(true);
        }
      });
      setHeld(true);
      note("захвачен");
      return true;
    } catch (e) {
      note(`отказ: ${(e as Error).name}: ${(e as Error).message}`);
      return false;
    }
  }, [note]);

  useEffect(() => {
    const onVisibility = () => {
      hidden.current = document.visibilityState === "hidden";
      note(`видимость: ${document.visibilityState}`);
      if (hidden.current) {
        if (want.current) {
          setReleasedOnHide((v) => v ?? false);
        }
      } else if (want.current) {
        void acquire().then((ok) => setReacquired(ok));
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [acquire, note]);

  useEffect(() => {
    onResult({ supported, acquired, releasedOnHide, reacquired });
  }, [onResult, supported, acquired, releasedOnHide, reacquired]);

  return (
    <Block title="1. Удержание экрана (Wake Lock)">
      <div>API: {supported ? "есть" : "НЕТ (нужен баннер «экран может погаснуть»)"}</div>
      <div>Состояние: {held ? "удерживается" : "не удерживается"}</div>
      <Row>
        <button
          className="cv-btn cv-btn--s"
          disabled={!supported}
          onClick={async () => {
            want.current = true;
            setReleasedOnHide(null);
            setReacquired(null);
            setAcquired(await acquire());
          }}
        >
          Захватить
        </button>
        <button
          className="cv-btn cv-btn--s"
          onClick={() => {
            want.current = false;
            void sentinel.current?.release();
          }}
        >
          Отпустить
        </button>
      </Row>
      <div>
        Захват удался: {acquired ? "да" : "нет"}; снят при сворачивании: {releasedOnHide === null ? "?" : releasedOnHide ? "да" : "нет"};
        захвачен снова после возврата: {reacquired === null ? "?" : reacquired ? "да" : "нет"}
      </div>
      <div style={{ opacity: 0.7 }}>Нажмите «Захватить», сверните приложение на 5 секунд и вернитесь.</div>
      <div style={mono}>{log.join("\n")}</div>
    </Block>
  );
}

/* ---------- microphone ---------- */

function MicBlock({ onResult }: { onResult: (r: { ok: boolean | null; error: string }) => void }) {
  const [state, setState] = useState<{ ok: boolean | null; text: string }>({ ok: null, text: "не проверялось" });

  return (
    <Block title="2. Микрофон (getUserMedia)">
      <div>
        Результат: <b>{state.ok === null ? "—" : state.ok ? "доступ есть" : "ОШИБКА"}</b> {state.text}
      </div>
      <button
        className="cv-btn cv-btn--s"
        onClick={async () => {
          if (!navigator.mediaDevices?.getUserMedia) {
            setState({ ok: false, text: "navigator.mediaDevices недоступен (нужен HTTPS?)" });
            onResult({ ok: false, error: "нет mediaDevices" });
            return;
          }
          try {
            const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
            const track = stream.getAudioTracks()[0];
            setState({ ok: true, text: `${track?.label ?? ""} ${JSON.stringify(track?.getSettings() ?? {})}` });
            onResult({ ok: true, error: "" });
            stream.getTracks().forEach((t) => t.stop());
          } catch (e) {
            const name = (e as Error).name;
            setState({ ok: false, text: `${name}: ${(e as Error).message}` });
            onResult({ ok: false, error: name });
          }
        }}
      >
        Запросить микрофон
      </button>
    </Block>
  );
}

/* ---------- Vosk + VAD ---------- */

interface Utterance {
  at: string;
  text: string;
  phrase: string | null;
  latencyMs: number;
}

interface VoskStats {
  loaded: boolean;
  utterances: number;
  matched: number;
  falsePerMinute: number | null;
  latencyMs: number | null;
  sizeMb: number | null;
  loadSeconds: number | null;
}

type VoskRecognizer = InstanceType<import("vosk-browser").Model["KaldiRecognizer"]>;

function VoskBlock({ onResult }: { onResult: (s: VoskStats) => void }) {
  const [modelUrl, setModelUrl] = useState(DEFAULT_MODEL_URL);
  const [status, setStatus] = useState("модель не загружена");
  const [sizeMb, setSizeMb] = useState<number | null>(null);
  const [loadSeconds, setLoadSeconds] = useState<number | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [listening, setListening] = useState(false);
  const [speaking, setSpeaking] = useState(false);
  const [utterances, setUtterances] = useState<Utterance[]>([]);
  const [listenSeconds, setListenSeconds] = useState(0);
  const model = useRef<import("vosk-browser").Model | null>(null);
  const recognizer = useRef<VoskRecognizer | null>(null);
  const vad = useRef<import("@ricky0123/vad-web").MicVAD | null>(null);
  const speechEndAt = useRef(0);
  const listenStart = useRef(0);

  const load = async () => {
    setStatus("загрузка…");
    try {
      let bytes: number | null = null;
      try {
        const head = await fetch(modelUrl, { method: "HEAD" });
        const len = head.headers.get("content-length");
        bytes = head.ok && len ? Number(len) : null;
      } catch {
        // size stays unknown
      }
      setSizeMb(bytes === null ? null : bytes / 1024 / 1024);
      const started = performance.now();
      const vosk = await import("vosk-browser");
      const m = await vosk.createModel(modelUrl);
      model.current = m;
      const rec = new m.KaldiRecognizer(16000, buildGrammar());
      rec.setWords(false);
      rec.on("result", (message) => {
        const result = (message as { result?: { text?: string } }).result;
        if (!result || !("text" in result)) {
          return;
        }
        const text = result.text ?? "";
        const latencyMs = performance.now() - speechEndAt.current;
        setUtterances((u) => [
          ...u.slice(-49),
          { at: new Date().toLocaleTimeString(), text, phrase: matchPhrase(text), latencyMs },
        ]);
      });
      recognizer.current = rec;
      setLoadSeconds((performance.now() - started) / 1000);
      setLoaded(true);
      setStatus("модель загружена (в Web Worker)");
    } catch (e) {
      setStatus(`ОШИБКА загрузки: ${(e as Error).message}`);
    }
  };

  const start = async () => {
    if (!recognizer.current) {
      return;
    }
    try {
      const { MicVAD } = await import("@ricky0123/vad-web");
      const rec = recognizer.current;
      vad.current = await MicVAD.new({
        model: "v5",
        baseAssetPath: VAD_ASSET_BASE,
        onnxWASMBasePath: ORT_WASM_BASE,
        onSpeechStart: () => setSpeaking(true),
        onSpeechEnd: (audio) => {
          setSpeaking(false);
          speechEndAt.current = performance.now();
          rec.acceptWaveformFloat(audio, 16000);
          rec.retrieveFinalResult();
        },
      });
      await vad.current.start();
      listenStart.current = performance.now();
      setListening(true);
      setStatus("слушаю: скажите фразу из списка");
    } catch (e) {
      setStatus(`ОШИБКА микрофона/VAD: ${(e as Error).name}: ${(e as Error).message}`);
    }
  };

  const stop = useCallback(async () => {
    await vad.current?.destroy();
    vad.current = null;
    setListenSeconds((s) => s + (performance.now() - listenStart.current) / 1000);
    setListening(false);
    setSpeaking(false);
  }, []);

  useEffect(
    () => () => {
      void vad.current?.destroy();
      recognizer.current?.remove();
      model.current?.terminate();
    },
    [],
  );

  const total = listening ? listenSeconds + (performance.now() - listenStart.current) / 1000 : listenSeconds;
  const matched = utterances.filter((u) => u.phrase !== null).length;
  const unmatched = utterances.length - matched;
  const medianLatency = median(utterances.map((u) => u.latencyMs));

  useEffect(() => {
    onResult({
      loaded,
      utterances: utterances.length,
      matched,
      // Results outside the grammar while the user stays silent are false triggers.
      falsePerMinute: listenSeconds > 0 ? unmatched / (listenSeconds / 60) : null,
      latencyMs: medianLatency,
      sizeMb,
      loadSeconds,
    });
  }, [onResult, loaded, utterances.length, matched, unmatched, listenSeconds, medianLatency, sizeMb, loadSeconds]);

  return (
    <Block title="3. Vosk + Silero VAD («Шеф»)">
      <div style={{ opacity: 0.7 }}>
        Модель: <code>web/scripts/fetch-lab-model.sh</code> кладёт её в <code>web/.lab-models/</code>. Адрес можно заменить.
      </div>
      <input className="cv-input" style={{ width: "100%" }} value={modelUrl} onChange={(e) => setModelUrl(e.target.value)} />
      <Row>
        <button className="cv-btn cv-btn--s" onClick={() => void load()} disabled={loaded}>
          Загрузить модель
        </button>
        <button className="cv-btn cv-btn--s" onClick={() => void start()} disabled={!loaded || listening}>
          Слушать
        </button>
        <button className="cv-btn cv-btn--s" onClick={() => void stop()} disabled={!listening}>
          Стоп
        </button>
      </Row>
      <div>
        Статус: {status}
        {speaking ? " — ГОВОРИТЕ (VAD слышит речь)" : ""}
      </div>
      <div>
        Размер загрузки: {sizeMb === null ? "?" : `${sizeMb.toFixed(1)} МБ`}; время загрузки:{" "}
        {loadSeconds === null ? "?" : `${loadSeconds.toFixed(1)} с`} (при повторе кэш браузера занижает время)
      </div>
      <div>
        Распознано фраз из грамматики: {matched}; прочих результатов: {unmatched}; слушаю: {Math.round(total)} с; медианная
        задержка от конца речи: {medianLatency === null ? "?" : `${Math.round(medianLatency)} мс`}
      </div>
      <details>
        <summary>Фразы грамматики</summary>
        <ul>
          {COOK_PHRASES.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      </details>
      <div style={{ ...mono, maxHeight: 200, overflow: "auto" }}>
        {utterances
          .slice()
          .reverse()
          .map((u) => `${u.at}  ${u.phrase ? "✓" : "✗"} «${u.text}»  ${Math.round(u.latencyMs)} мс`)
          .join("\n")}
      </div>
      <Row>
        <button className="cv-btn cv-btn--s" onClick={() => setUtterances([])}>
          Очистить список
        </button>
        <button className="cv-btn cv-btn--s" onClick={() => setListenSeconds(0)}>
          Обнулить время прослушивания
        </button>
      </Row>
      <div style={{ opacity: 0.7 }}>
        Тест ложных срабатываний: нажмите «Слушать» и 10 минут молчите/включите кухонный шум. Любой результат без фразы из
        грамматики считается ложным.
      </div>
    </Block>
  );
}

/* ---------- timer ---------- */

interface TimerRun {
  scenario: "open" | "background";
  expectedMs: number;
  firedMs: number;
  audioState: string;
  vibrate: string;
}

function TimerBlock({
  onResult,
}: {
  onResult: (r: { sound: { open: Verdict; background: Verdict }; vibration: { open: Verdict; background: Verdict } }) => void;
}) {
  const [seconds, setSeconds] = useState(10);
  const [aheadSound, setAheadSound] = useState(false);
  const [left, setLeft] = useState<number | null>(null);
  const [run, setRun] = useState<TimerRun | null>(null);
  const [sound, setSound] = useState<{ open: Verdict; background: Verdict }>({ open: "unknown", background: "unknown" });
  const [vibration, setVibration] = useState<{ open: Verdict; background: Verdict }>({ open: "unknown", background: "unknown" });
  const ctx = useRef<AudioContext | null>(null);
  const timeout = useRef<number | null>(null);
  const tick = useRef<number | null>(null);
  const wasHidden = useRef(false);

  useEffect(() => onResult({ sound, vibration }), [onResult, sound, vibration]);

  useEffect(() => {
    const onVisibility = () => {
      if (document.visibilityState === "hidden") {
        wasHidden.current = true;
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, []);

  useEffect(
    () => () => {
      if (timeout.current) window.clearTimeout(timeout.current);
      if (tick.current) window.clearInterval(tick.current);
    },
    [],
  );

  const beep = (at: number) => {
    const c = ctx.current;
    if (!c) {
      return;
    }
    for (let i = 0; i < 3; i++) {
      const osc = c.createOscillator();
      const gain = c.createGain();
      osc.frequency.value = 880;
      gain.gain.value = 0.4;
      osc.connect(gain).connect(c.destination);
      osc.start(at + i * 0.4);
      osc.stop(at + i * 0.4 + 0.2);
    }
  };

  const startTimer = () => {
    // The first tap unlocks audio: create/resume the context inside the gesture.
    ctx.current ??= new (window.AudioContext ?? (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext)();
    void ctx.current.resume();
    const silent = ctx.current.createBuffer(1, 1, 22050);
    const src = ctx.current.createBufferSource();
    src.buffer = silent;
    src.connect(ctx.current.destination);
    src.start(0);

    if (timeout.current) window.clearTimeout(timeout.current);
    if (tick.current) window.clearInterval(tick.current);
    wasHidden.current = document.visibilityState === "hidden";
    setRun(null);
    const startedAt = performance.now();
    const expected = startedAt + seconds * 1000;
    setLeft(seconds);
    tick.current = window.setInterval(() => setLeft(Math.max(0, Math.round((expected - performance.now()) / 1000))), 500);
    if (aheadSound) {
      beep(ctx.current.currentTime + seconds);
    }
    timeout.current = window.setTimeout(() => {
      if (tick.current) window.clearInterval(tick.current);
      setLeft(0);
      if (!aheadSound) {
        beep(ctx.current?.currentTime ?? 0);
      }
      const vibrated = typeof navigator.vibrate === "function" ? navigator.vibrate([400, 150, 400, 150, 400]) : null;
      setRun({
        scenario: wasHidden.current ? "background" : "open",
        expectedMs: seconds * 1000,
        firedMs: performance.now() - startedAt,
        audioState: ctx.current?.state ?? "нет контекста",
        vibrate: vibrated === null ? "navigator.vibrate нет" : vibrated ? "вызов принят" : "вызов отклонён",
      });
    }, seconds * 1000);
  };

  const scenario = run?.scenario ?? "open";

  return (
    <Block title="4. Таймер: звук и вибрация">
      <Row>
        <label>
          Секунд:{" "}
          <input className="cv-input" type="number" min={3} max={600} value={seconds} onChange={(e) => setSeconds(Number(e.target.value) || 10)} style={{ width: 80 }} />
        </label>
        <label>
          <input type="checkbox" checked={aheadSound} onChange={(e) => setAheadSound(e.target.checked)} /> звук запланирован заранее (AudioContext)
        </label>
      </Row>
      <Row>
        <button className="cv-btn cv-btn--s" onClick={startTimer}>
          Запустить таймер
        </button>
        <b>{left === null ? "" : `осталось ${left} с`}</b>
      </Row>
      <div style={{ opacity: 0.7 }}>
        Сценарий «открыто»: оставьте приложение на экране. Сценарий «фон»: после запуска сверните приложение (или
        заблокируйте экран) и дождитесь сигнала.
      </div>
      {run && (
        <div>
          Сработал: {run.scenario === "background" ? "ФОН" : "ОТКРЫТО"}; опоздание {Math.round(run.firedMs - run.expectedMs)} мс;
          AudioContext: {run.audioState}; вибрация: {run.vibrate}
        </div>
      )}
      {run && (
        <>
          <div>Оцените сценарий «{scenario === "background" ? "фон" : "открыто"}»:</div>
          <Verdicts label="Слышен звук" value={sound[scenario]} onChange={(v) => setSound((s) => ({ ...s, [scenario]: v }))} />
          <Verdicts label="Была вибрация" value={vibration[scenario]} onChange={(v) => setVibration((s) => ({ ...s, [scenario]: v }))} />
        </>
      )}
    </Block>
  );
}

/* ---------- page ---------- */

export default function CookLab() {
  const tgPlatform = (window as unknown as { Telegram?: { WebApp?: { platform?: string } } }).Telegram?.WebApp?.platform;
  const [platform, setPlatform] = useState(detectPlatform(navigator.userAgent, tgPlatform));
  const [wake, setWake] = useState({ supported: false, acquired: false, releasedOnHide: null as boolean | null, reacquired: null as boolean | null });
  const [mic, setMic] = useState<{ ok: boolean | null; error: string }>({ ok: null, error: "" });
  const [vosk, setVosk] = useState<VoskStats>({ loaded: false, utterances: 0, matched: 0, falsePerMinute: null, latencyMs: null, sizeMb: null, loadSeconds: null });
  const [timer, setTimer] = useState<{ sound: { open: Verdict; background: Verdict }; vibration: { open: Verdict; background: Verdict } }>({
    sound: { open: "unknown", background: "unknown" },
    vibration: { open: "unknown", background: "unknown" },
  });
  const [copied, setCopied] = useState("");

  const report = buildReport({
    platform,
    wakeLock: wake,
    mic,
    vosk,
    latencyMs: vosk.latencyMs,
    sizeMb: vosk.sizeMb,
    loadSeconds: vosk.loadSeconds,
    timerSound: timer.sound,
    timerVibration: timer.vibration,
  });

  return (
    <div className="cv-root" style={{ padding: 12, maxWidth: 720, margin: "0 auto" }}>
      <h1 style={{ fontSize: 20 }}>F0-1: прототип «Шефа» (временная страница)</h1>
      <div>
        Контекст: {window.isSecureContext ? "HTTPS/secure" : "НЕ secure — микрофон и wake lock не заработают"}; Telegram:{" "}
        {tgPlatform ?? "нет"}
      </div>
      <div style={{ ...mono, opacity: 0.7 }}>{navigator.userAgent}</div>
      <label>
        Платформа в отчёте:{" "}
        <input className="cv-input" value={platform} onChange={(e) => setPlatform(e.target.value)} style={{ width: "100%" }} />
      </label>

      <WakeLockBlock onResult={setWake} />
      <MicBlock onResult={setMic} />
      <VoskBlock onResult={setVosk} />
      <TimerBlock onResult={setTimer} />

      <Block title="Отчёт (строка таблицы DESIGN §15)">
        <div style={mono}>{report}</div>
        <Row>
          <button
            className="cv-btn cv-btn--primary"
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(report);
                setCopied("скопировано");
              } catch {
                setCopied("не удалось скопировать: выделите текст вручную");
              }
            }}
          >
            Скопировать отчёт
          </button>
          <span>{copied}</span>
        </Row>
      </Block>
    </div>
  );
}
