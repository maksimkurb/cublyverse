import { useEffect, useId, useRef, type CSSProperties, type ReactNode } from "react";

import { useKubiMotion } from "./motion";

import "./kubi.css";
import "./tokens.css";

/**
 * Kubi, the «Живой Куби» mascot cube (port of the approved mock generator).
 *
 * The fill level inside the cube says how much there is (full = have,
 * partial = low, empty = none); the face says what to do about it.
 */

export type KubiApp = "reminders" | "craft" | "food" | "health" | "profile";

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
  health: { col: "#0e6f9c", top: "#6cbfe0", side: "#074a69", etop: "#e4f5fc", eside: "#66aecb" },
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
  // `kb-look` moves the gaze, `kb-eyes` blinks.
  const eyes = (children: ReactNode) => (
    <g className="kb-look">
      <g className="kb-eyes">{children}</g>
    </g>
  );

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
          <path className="kb-brows" d="M26 50q7-6 15-2M59 46q8-4 15 2" {...s} />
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
          <Pivot x={50} y={78} className="kb-mouth">
            <path d="M32 78h36c0 12-8 19-18 19s-18-7-18-19z" fill={c} />
            <path d="M41 92c3-7 15-7 18 0-5 5-13 5-18 0z" fill="#ff8f7a" />
          </Pivot>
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
          <Pivot x={50} y={80} className="kb-mouth">
            <path d="M37 82c0-5 26-5 26 0 0 9-6 13-13 13s-13-4-13-13z" fill={c} />
          </Pivot>
        </>
      );
    case "wink":
      return (
        <>
          {eyes(eye(34, 63, 5.4, 7.2))}
          <g className="kb-wink-open">{eye(66, 63, 5.4, 7.2)}</g>
          <path className="kb-wink-shut" d="M58 65q8-9 16 0" {...s} />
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

/**
 * A group whose CSS transforms turn around (x, y). Plain SVG translates give
 * the same pivot in every engine, without relying on `transform-box`.
 */
function Pivot({ x, y, className, children }: { x: number; y: number; className: string; children: ReactNode }) {
  return (
    <g transform={`translate(${x} ${y})`}>
      <g className={className}>
        <g transform={`translate(${-x} ${-y})`}>{children}</g>
      </g>
    </g>
  );
}

/** Faces shown only while a reaction plays (see `kubi.css`). */
function reactionFaces(c: string): ReactNode {
  const s = {
    stroke: c,
    strokeWidth: 4.2,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    fill: "none",
  };
  return (
    <>
      <g className="kb-alt kb-alt--joy">
        <path d="M26 66q8-12 16 0M58 66q8-12 16 0" {...s} />
        <path d="M33 77h34c0 12-8 19-17 19s-17-7-17-19z" fill={c} />
        <path d="M41 91c3-6 15-6 18 0-5 5-13 5-18 0z" fill="#ff8f7a" />
      </g>
      <g className="kb-alt kb-alt--wow">
        <ellipse cx={34} cy={62} rx={7.5} ry={9} fill={c} />
        <ellipse cx={66} cy={62} rx={7.5} ry={9} fill={c} />
        <ellipse cx={50} cy={86} rx={8} ry={9} fill={c} />
        <path d="M24 46q8-7 17-4M59 42q9-3 17 4" {...s} />
      </g>
      <g className="kb-alt kb-alt--no">
        <path d="M27 60l14 5-14 5M73 60l-14 5 14 5" {...s} />
        <path d="M37 86q6.5-6 13 0t13 0" {...s} />
      </g>
      <g className="kb-alt kb-alt--dizzy">
        {[34, 66].map((x) => (
          <Pivot key={x} x={x} y={63} className="kb-swirl">
            <path d={`M${x} 63a2.5 2.5 0 0 1 5 0a5 5 0 0 1-10 0a7.5 7.5 0 0 1 15 0`} {...s} strokeWidth={3} />
          </Pivot>
        ))}
        <path d="M36 86q7-7 14 0t14 0" {...s} />
      </g>
    </>
  );
}

const STAR = "M0-10 3-3 10 0 3 3 0 10-3 3-10 0-3-3Z";

/** Sparkles, the falling drop, dizzy stars and alarm marks; hidden at rest. */
function reactionEffects(colour: string): ReactNode {
  return (
    <g className="kb-fx">
      {[
        [14, 40, -18, -4],
        [106, 36, 14, -2],
        [8, 76, -18, 2],
        [110, 72, 14, 4],
        [58, 26, 2, -12],
      ].map(([x, y, dx, dy], index) => (
        <g key={index} transform={`translate(${x} ${y})`}>
          <path
            className="kb-spark"
            d={STAR}
            fill={index % 2 ? "#ffd23f" : "#fff"}
            stroke="#c97a00"
            strokeWidth={2}
            style={{ "--kb-dx": `${dx}px`, "--kb-dy": `${dy}px` } as CSSProperties}
          />
        </g>
      ))}
      <g transform="translate(50 30)">
        <g className="kb-drop">
          <rect x={-11} y={-11} width={22} height={22} rx={6} fill={colour} stroke="#fff" strokeWidth={2.5} />
        </g>
      </g>
      <g transform="translate(60 12)">
        {[0, 1, 2].map((index) => (
          <g key={index} className={`kb-star kb-star--${index}`}>
            <path d={STAR} fill="#ffd23f" stroke="#c97a00" strokeWidth={2} />
          </g>
        ))}
      </g>
      <path className="kb-bang" d="M-6 34l12 8M-8 58h12M14 12l8 12M126 22l-10 9M128 46h-12" stroke="#c97a00" strokeWidth={6} strokeLinecap="round" />
    </g>
  );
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
  /** Rolls like a die while something is being put together. */
  tumbling?: boolean;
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
  tumbling = false,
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
  const ref = useKubiMotion({
    colour: pal.col,
    top: pal.top,
    side: pal.side,
    emptyTop: pal.etop,
    emptySide: pal.eside,
    full,
    level: y,
  });
  const height = Math.round((size * Number(vb.split(" ")[3])) / 120);

  // The face blinks into a new mood instead of jumping; not on the first paint.
  const firstMood = useRef(mood);
  const moodChanged = useRef(false);
  if (mood !== firstMood.current) {
    moodChanged.current = true;
  }

  // A new level sloshes on its way there.
  const lastFill = useRef(f);
  useEffect(() => {
    const element = ref.current;
    if (lastFill.current === f || !element) {
      return;
    }
    lastFill.current = f;
    element.removeAttribute("data-slosh");
    element.getBoundingClientRect();
    element.setAttribute("data-slosh", "");
    const timer = window.setTimeout(() => element.removeAttribute("data-slosh"), 1300);
    return () => window.clearTimeout(timer);
  }, [f, ref]);

  const level = { transform: `translateY(${y - 28}px)` };
  const classes = ["kb-kubi", `kb-mood-${mood}`, size <= 64 ? "kb-kubi--small" : "", className ?? ""];

  return (
    <svg
      ref={ref}
      className={classes.filter(Boolean).join(" ")}
      data-tumble={tumbling ? "" : undefined}
      viewBox={vb}
      width={size}
      height={height}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      focusable="false"
    >
      {shadow && (
        <Pivot x={60} y={117} className="kb-shadow">
          <ellipse cx={60} cy={117} rx={52} ry={5} fill="#000" opacity={0.12} />
        </Pivot>
      )}
      <clipPath id={shadowClip}>
        {Array.from({ length: 21 }, (_, k) => (
          <rect key={k} x={8 + k} y={28 - k * 0.8} width={84} height={84} rx={20} />
        ))}
      </clipPath>
      <clipPath id={faceClip}>
        <rect x={8} y={28} width={84} height={84} rx={20} />
      </clipPath>
      <Pivot x={60} y={112} className="kb-act">
        <Pivot x={60} y={66} className="kb-turn">
          <Pivot x={60} y={112} className="kb-idle">
            <g clipPath={`url(#${shadowClip})`}>
              <rect className="kb-paint" x={0} y={0} width={124} height={124} fill={full ? pal.side : pal.eside} />
              <path className="kb-paint" d="M0 -10H130V0L86 35H0Z" fill={full ? pal.top : pal.etop} />
              <path className="kb-level" style={level} d="M80 28H86L124 -2V210H80Z" fill={pal.side} />
            </g>
            <g clipPath={`url(#${faceClip})`}>
              <rect x={8} y={28} width={84} height={84} fill="#fff" />
              <g className="kb-level" style={level}>
                <Pivot x={50} y={28} className="kb-slosh">
                  <rect x={-10} y={28} width={120} height={110} fill={pal.col} />
                  <rect className="kb-paint" x={-10} y={28} width={120} height={5} fill={full ? pal.col : pal.top} />
                </Pivot>
              </g>
              {mood === "cook" && f > 0 && (
                <g className="kb-bubbles" fill="#fff">
                  <circle cx={20} cy={106} r={3.5} />
                  <circle cx={77} cy={108} r={4.5} />
                  <circle cx={84} cy={104} r={2.5} />
                </g>
              )}
            </g>
            <Pivot x={50} y={72} className="kb-faceact">
              <g key={mood} className={moodChanged.current ? "kb-face kb-face--in" : "kb-face"}>
                {face(mood, fc)}
              </g>
              {/* Reaction eyes need the level above them to be white on colour. */}
              {reactionFaces(f >= 0.7 ? "#fff" : INK)}
            </Pivot>
            {mood === "worry" && (
              <g transform="translate(84 40)">
                <path className="kb-sweat" d="M0 0c5 7 6 9 6 12a6 6 0 0 1-12 0c0-3 1-5 6-12z" fill="#7fd0ff" stroke="#fff" strokeWidth={1.5} />
              </g>
            )}
            {steam && (
              <g className="kb-steam" stroke="#fff" strokeWidth={5} strokeLinecap="round" fill="none">
                <path d="M46 6c-5-4 5-7 0-12" />
                <path d="M68 4c-5-4 5-7 0-12" />
                <path d="M90 6c-5-4 5-7 0-12" />
              </g>
            )}
          </Pivot>
        </Pivot>
      </Pivot>
      {reactionEffects(pal.col)}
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
