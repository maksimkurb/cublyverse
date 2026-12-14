// Short WebAudio tones for voice start/stop feedback. Kept tiny and guarded:
// sound is an enhancement, a blocked or missing AudioContext is ignored.

let audioCtx: AudioContext | null = null;

type ToneKind = "start" | "stop";

/** Plays the short start (rising) or stop (falling) tone of the recorder. */
export function playVoiceTone(kind: ToneKind): void {
  try {
    const Ctor = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!Ctor) {
      return;
    }
    audioCtx ??= new Ctor();
    const ctx = audioCtx;
    if (ctx.state === "suspended") {
      void ctx.resume();
    }
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "sine";
    osc.frequency.setValueAtTime(kind === "start" ? 520 : 700, ctx.currentTime);
    osc.frequency.exponentialRampToValueAtTime(kind === "start" ? 760 : 420, ctx.currentTime + 0.08);
    gain.gain.setValueAtTime(0.0001, ctx.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.06, ctx.currentTime + 0.01);
    gain.gain.exponentialRampToValueAtTime(0.0001, ctx.currentTime + 0.12);
    osc.connect(gain).connect(ctx.destination);
    osc.start();
    osc.stop(ctx.currentTime + 0.14);
  } catch {
    // Sound is optional feedback.
  }
}
