import type { CSSProperties } from "react";

import { useMedia, WIDE_QUERY } from "../media";
import { useMascot } from "./mascot";
import { useKubiMotion } from "./motion";
import { BOX, CANVAS_H, CANVAS_W, FLOOR } from "./painter";
import { SIZE, type KubiApp, type KubiMood, type Mascot } from "./voxels";

import "./kubi.css";
import "./tokens.css";

export type { KubiApp, KubiMood } from "./voxels";

/**
 * Kubi, the mascot: a voxel cube that may look like an animal.
 *
 * The level inside the cube says how much there is (full = have, partial = low,
 * empty = none); the face says what to do about it.
 */
export interface KubiProps {
  mood: KubiMood;
  /** 0..1: how much there is. */
  fill: number;
  app?: KubiApp;
  /** Shape; by default the one the user chose. */
  mascot?: Mascot;
  /** Rendered width in px; by default the one of the head of a screen. */
  size?: number;
  /** Accessible label; without it the cube is decorative. */
  label?: string;
  steam?: boolean;
  shadow?: boolean;
  className?: string;
  /** Turns in the air while something is being put together. */
  tumbling?: boolean;
  /** A picture among others: it neither moves by itself nor plays reactions. */
  still?: boolean;
}

/**
 * More pixels than this are hardly seen on a phone. Firefox copies the picture
 * out of WebGL through memory, so its frames get dearer with every pixel.
 */
const MAX_PIXELS = 400;

/**
 * One size in the head of every screen and in the chat: two lines of a headline
 * are as tall, so Kubi takes no room of its own.
 */
export const KUBI_SIZE = 72;
/** Next to the side menu there is more room in the head. */
export const KUBI_SIZE_WIDE = 112;

/** The size of Kubi in the head of a screen. */
export const useKubiSize = (): number => (useMedia(WIDE_QUERY) ? KUBI_SIZE_WIDE : KUBI_SIZE);

/** The body stands on the lower edge of its box; ears and jumps reach over the upper one. */
export function Kubi({
  mood,
  fill,
  app = "reminders",
  mascot,
  size: givenSize,
  label,
  steam = false,
  shadow = true,
  className,
  tumbling = false,
  still = false,
}: KubiProps) {
  const chosen = useMascot();
  const headSize = useKubiSize();
  const size = givenSize ?? headSize;
  const unit = size / BOX;
  const ratio = Math.min(3, Math.max(1, window.devicePixelRatio || 1));
  const width = Math.min(MAX_PIXELS, Math.round(CANVAS_W * unit * ratio));
  const share = Math.min(1, Math.max(0, fill));
  // Neither «a little» nor «almost full» may look like nothing or everything.
  const layers = share === 0 || share >= 0.99 ? Math.round(share) * SIZE : Math.min(SIZE - 1, Math.max(1, Math.round(share * SIZE)));
  const ref = useKubiMotion({ mascot: mascot ?? chosen, app, mood, layers, shadow, steam, tumbling, still, small: size <= 40, head: givenSize === undefined && !still }, width);
  const height = Math.round((size * 118) / 120);
  const floor = 4.2 * unit;
  return (
    <span
      ref={ref}
      className={["kb-kubi", `kb-mood-${mood}`, className].filter(Boolean).join(" ")}
      data-tumble={tumbling ? "" : undefined}
      style={{ width: size, height }}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      <canvas
        width={width}
        height={Math.round((width * CANVAS_H) / CANVAS_W)}
        style={{
          width: CANVAS_W * unit,
          height: CANVAS_H * unit,
          left: ((BOX - CANVAS_W) / 2) * unit,
          top: height - floor - FLOOR * unit,
        }}
      />
    </span>
  );
}

export interface FillRingProps {
  /** 0..1: how much there is, or how much is done. */
  fill: number;
  /** Ring colour; the section accent by default. A material brings its own. */
  color?: string;
  /** A centre dot in the same colour: a craft material without a photo. */
  dot?: boolean;
  /** Accessible label such as «нет», «мало», «есть»; decorative without it. */
  label?: string;
}

/**
 * A 28px ring as the left object of a row: «how much there is». Never in the
 * place of a checkbox. Hairlines keep white and very light colours visible.
 */
export function FillRing({ fill, color, dot, label }: FillRingProps) {
  const percent = Math.round(Math.min(1, Math.max(0, fill)) * 100);
  const style = color ? ({ "--kb-ring-c": color } as CSSProperties) : undefined;
  return (
    <span className="kb-ring" style={style} role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      <svg viewBox="0 0 28 28" width="28" height="28" aria-hidden="true">
        <circle className="kb-ring__track" cx="14" cy="14" r="11.5" />
        {/* The rim under the arc says how full a white or a black material is. */}
        {percent > 0 && percent < 100 && (
          // A little longer than the arc at both ends, so the ends are drawn too.
          <circle className="kb-ring__rim" cx="14" cy="14" r="11.5" pathLength={100} strokeDasharray={`${percent + 2.4} 100`} strokeDashoffset={1.2} transform="rotate(-90 14 14)" />
        )}
        {percent > 0 && (
          <circle className="kb-ring__fill" cx="14" cy="14" r="11.5" pathLength={100} strokeDasharray={`${percent} 100`} transform="rotate(-90 14 14)" />
        )}
        <circle className="kb-ring__edge" cx="14" cy="14" r="13.6" />
        <circle className="kb-ring__edge" cx="14" cy="14" r="9.4" />
        {dot && <circle className="kb-ring__dot" cx="14" cy="14" r="5" />}
      </svg>
    </span>
  );
}

const MAX_PIPS = 21;
const numberFormat = new Intl.NumberFormat("ru-RU");

export interface FillPipsProps {
  have: number;
  total: number;
  /** Accessible stem, e.g. «Продуктов дома» — rendered as «N из M». */
  label: string;
  /** Says on the screen what is counted. */
  prefix?: string;
}

/** «N из M» as small filled squares, with the accessible text beside it. */
export function FillPips({ have, total, label, prefix }: FillPipsProps) {
  const safeTotal = Math.max(0, total);
  const safeHave = Math.min(safeTotal, Math.max(0, have));
  const count = `${numberFormat.format(safeHave)} из ${numberFormat.format(safeTotal)}`;
  // Past this many the squares stop being countable: the number says it.
  const squares = safeTotal <= MAX_PIPS ? safeTotal : 0;
  return (
    <span className="kb-pips" role="img" aria-label={`${label}: ${count}`}>
      <span aria-hidden="true">{prefix ? `${prefix} ${count}` : count}</span>
      <span className="kb-pips__row" aria-hidden="true">
        {Array.from({ length: squares }, (_, i) => (
          <i key={i} className={i < safeHave ? "kb-pips__pip kb-pips__pip--on" : "kb-pips__pip"} />
        ))}
      </span>
    </span>
  );
}
