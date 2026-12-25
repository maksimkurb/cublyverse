import { useId, type CSSProperties, type ReactNode } from "react";

import "./kubi.css";
import "./tokens.css";

/**
 * Kubi, the «Живой Куби» mascot cube (port of the approved mock generator).
 *
 * The fill level inside the cube says how much there is (full = have,
 * partial = low, empty = none); the face says what to do about it.
 */

export type KubiApp = "reminders" | "craft" | "food" | "profile";

export type KubiMood =
  | "wait"
  | "glad"
  | "worry"
  | "cook"
  | "almost"
  | "talk"
  | "listen"
  | "wink"
  | "calm";

export interface KubiPalette {
  /** Fill colour inside the cube. */
  col: string;
  /** Top face accent (light strip on partial fill). */
  top: string;
  /** Side face, fully filled. */
  side: string;
  /** Top face of the empty cube. */
  etop: string;
  /** Side face of the empty cube. */
  eside: string;
}

/** Cube palettes per mini-app, from the mocks. */
export const KUBI_PALETTES: Record<KubiApp, KubiPalette> = {
  reminders: { col: "#3f51e0", top: "#8c99f5", side: "#2a37b0", etop: "#e9ebff", eside: "#8a97ee" },
  craft: { col: "#0b7a5f", top: "#4fbf9c", side: "#075540", etop: "#e6fbf2", eside: "#5cbc9c" },
  food: { col: "#cf3a1c", top: "#ff8a63", side: "#96240c", etop: "#fff6dc", eside: "#e09a14" },
  profile: { col: "#7446d6", top: "#a98bf0", side: "#4b2796", etop: "#f3edff", eside: "#9d80e6" },
};

const INK = "#14163a";

function face(mood: KubiMood, c: string): ReactNode {
  const s = {
    stroke: c,
    strokeWidth: 4.2,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    fill: "none",
  };
  const g = c !== "#fff" ? "#fff" : INK;
  const eye = (x: number, y: number, rx = 5.2, ry = 7) => (
    <>
      <ellipse cx={x} cy={y} rx={rx} ry={ry} fill={c} />
      <circle cx={x + 2} cy={y - 3} r={1.9} fill={g} />
    </>
  );
  const eyes = (children: ReactNode) => <g className="kb-eyes">{children}</g>;

  switch (mood) {
    case "wait":
      return (
        <>
          {eyes(
            <>
              {eye(34, 65, 6, 8)}
              {eye(66, 65, 6, 8)}
            </>,
          )}
          <path d="M26 50q7-6 15-2M59 46q8-4 15 2" {...s} />
          <ellipse cx={50} cy={87} rx={6} ry={6.5} {...s} />
        </>
      );
    case "worry":
      return (
        <>
          {eyes(
            <>
              {eye(34, 56, 5, 6.5)}
              {eye(66, 56, 5, 6.5)}
            </>,
          )}
          <path d="M26 46l14-7M74 46l-14-7" {...s} />
          <path d="M37 74q6.5-6 13 0t13 0" {...s} />
        </>
      );
    case "cook":
      return (
        <>
          {eyes(
            <>
              {eye(34, 62)}
              {eye(66, 62)}
            </>,
          )}
          <path d="M32 78h36c0 12-8 19-18 19s-18-7-18-19z" fill={c} />
          <path d="M41 92c3-7 15-7 18 0-5 5-13 5-18 0z" fill="#ff8f7a" />
        </>
      );
    case "almost":
      return (
        <>
          {eyes(
            <>
              {eye(34, 65)}
              {eye(66, 65)}
            </>,
          )}
          <path d="M25 52l15 1M60 50q8-7 15-3" {...s} />
          <path d="M39 86q12 2 23-5" {...s} />
        </>
      );
    case "glad":
      return (
        <>
          <path d="M26 66q8-11 16 0M58 66q8-11 16 0" {...s} />
          <path d="M34 80q16 17 32 0" {...s} />
        </>
      );
    case "talk":
      return (
        <>
          {eyes(
            <>
              {eye(34, 62, 5.4, 7.2)}
              {eye(66, 62, 5.4, 7.2)}
            </>,
          )}
          <path d="M37 82c0-5 26-5 26 0 0 9-6 13-13 13s-13-4-13-13z" fill={c} />
        </>
      );
    case "wink":
      return (
        <>
          {eyes(eye(34, 63, 5.4, 7.2))}
          <path d="M58 65q8-9 16 0" {...s} />
          <path d="M36 82q14 13 28 0" {...s} />
        </>
      );
    case "listen":
      return (
        <>
          {eyes(
            <>
              {eye(34, 66, 5.4, 7.2)}
              {eye(66, 66, 5.4, 7.2)}
            </>,
          )}
          <path d="M27 51q7-5 14-1M59 50q8-4 14 1" {...s} />
          <path d="M42 85q8 6 16 0" {...s} />
        </>
      );
    case "calm":
      return (
        <>
          {eyes(
            <>
              {eye(34, 64)}
              {eye(66, 64)}
            </>,
          )}
          <path d="M40 84q10 8 20 0" {...s} />
        </>
      );
  }
}

export interface KubiProps {
  mood: KubiMood;
  /** 0..1: how much there is. */
  fill: number;
  app?: KubiApp;
  palette?: KubiPalette;
  /** Rendered width in px; height follows the viewBox ratio. */
  size?: number;
  /** Accessible label; without it the cube is decorative. */
  label?: string;
  steam?: boolean;
  shadow?: boolean;
  className?: string;
}

/** The Kubi cube SVG. Clip ids are unique per instance (via `useId`). */
export function Kubi({
  mood,
  fill,
  app = "reminders",
  palette,
  size = 140,
  label,
  steam = false,
  shadow = true,
  className,
}: KubiProps) {
  const rawId = useId().replace(/[^a-zA-Z0-9]/g, "");
  const shadowClip = `kbsh${rawId}`;
  const faceClip = `kbfa${rawId}`;
  const pal = palette ?? KUBI_PALETTES[app];
  const f = Math.min(1, Math.max(0, fill));
  const y = 112 - 84 * f;
  const full = f >= 0.99;
  const fc = f >= 0.6 ? "#fff" : INK;
  const vb = steam ? "0 -10 120 134" : "0 6 120 118";
  const height = Math.round((size * Number(vb.split(" ")[3])) / 120);

  return (
    <svg
      className={className ? `kb-kubi ${className}` : "kb-kubi"}
      viewBox={vb}
      width={size}
      height={height}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      focusable="false"
    >
      {shadow && <ellipse cx={60} cy={117} rx={52} ry={5} fill="#000" opacity={0.12} />}
      <clipPath id={shadowClip}>
        {Array.from({ length: 21 }, (_, k) => (
          <rect key={k} x={8 + k} y={28 - k * 0.8} width={84} height={84} rx={20} />
        ))}
      </clipPath>
      <clipPath id={faceClip}>
        <rect x={8} y={28} width={84} height={84} rx={20} />
      </clipPath>
      <g clipPath={`url(#${shadowClip})`}>
        <rect x={0} y={0} width={124} height={124} fill={full ? pal.side : pal.eside} />
        <path d="M0 -10H130V0L86 35H0Z" fill={full ? pal.top : pal.etop} />
        {f > 0 && !full && <path d={`M80 ${y}H86L124 ${y - 30}V124H80Z`} fill={pal.side} />}
      </g>
      <g clipPath={`url(#${faceClip})`}>
        <rect x={8} y={28} width={84} height={84} fill="#fff" />
        {f > 0 && (
          <>
            <rect x={8} y={y} width={84} height={112 - y} fill={pal.col} />
            {!full && <rect x={8} y={y} width={84} height={5} fill={pal.top} />}
          </>
        )}
      </g>
      {face(mood, fc)}
      {steam && (
        <path
          d="M46 6c-5-4 5-7 0-12M68 4c-5-4 5-7 0-12M90 6c-5-4 5-7 0-12"
          stroke="#fff"
          strokeWidth={5}
          strokeLinecap="round"
          fill="none"
        />
      )}
    </svg>
  );
}

export interface FillCubeProps {
  /** 0..1: none / low / have. */
  fill: number;
  /** Cube colour; defaults to the section accent token. */
  color?: string;
  size?: number;
  /** Accessible label such as «нет», «мало», «есть»; decorative without it. */
  label?: string;
}

/** A small fill cube used as the left object of stock/pantry rows. */
export function FillCube({ fill, color, size = 44, label }: FillCubeProps) {
  const f = Math.min(1, Math.max(0, fill));
  const style = {
    "--kb-cube-s": `${size}px`,
    "--kb-cube-f": `${Math.round(f * 100)}%`,
    ...(color ? { "--kb-cube-c": color } : {}),
  } as CSSProperties;
  return (
    <span
      className={f >= 0.99 ? "kb-cube kb-cube--full" : "kb-cube"}
      style={style}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    />
  );
}

const MAX_PIPS = 21;
const numberFormat = new Intl.NumberFormat("ru-RU");

export interface FillPipsProps {
  have: number;
  total: number;
  /** Accessible stem, e.g. «Продуктов дома» — rendered as «N из M». */
  label: string;
}

/** «N из M» as small filled squares, with the accessible text beside it. */
export function FillPips({ have, total, label }: FillPipsProps) {
  const safeTotal = Math.max(0, total);
  const safeHave = Math.min(safeTotal, Math.max(0, have));
  const count = `${numberFormat.format(safeHave)} из ${numberFormat.format(safeTotal)}`;
  // Past this many the squares stop being countable: the number says it.
  const squares = safeTotal <= MAX_PIPS ? safeTotal : 0;
  return (
    <span className="kb-pips" role="img" aria-label={`${label}: ${count}`}>
      <span aria-hidden="true">{count}</span>
      <span className="kb-pips__row" aria-hidden="true">
        {Array.from({ length: squares }, (_, i) => (
          <i key={i} className={i < safeHave ? "kb-pips__pip kb-pips__pip--on" : "kb-pips__pip"} />
        ))}
      </span>
    </span>
  );
}
