import type { ReactNode } from "react";

import "./kubi.css";

/**
 * Simple drawn dishes seen from above, used when a recipe has no photo.
 * These are generic plates by dish kind, not photographs of real food.
 */

export type DishKind = "soup" | "porridge" | "main" | "buckwheat" | "lentil" | "syrniki" | "salad" | "generic";

function leaf(x: number, y: number, a: number, c = "#4d9a3c"): ReactNode {
  return (
    <path
      key={`${x}-${y}-${a}`}
      transform={`translate(${x} ${y}) rotate(${a})`}
      d="M0 0c3-4 8-4 11 0-3 4-8 4-11 0z"
      fill={c}
    />
  );
}

function soup(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#fff" />
      <circle cx={50} cy={50} r={42} fill="none" stroke="#2d3f9e" strokeWidth={2.2} strokeDasharray="1.5 5.1" strokeLinecap="round" />
      <circle cx={50} cy={50} r={36} fill="#7e1231" />
      <circle cx={50} cy={51.5} r={33} fill="#b01f3e" />
      <path d="M24 45l13-6M29 66l12 3M63 72l10-8M66 33l9 7M46 24l11 2" stroke="#e4572e" strokeWidth={3.2} strokeLinecap="round" />
      <path d="M41 48c-2-9 8-16 16-11 9 2 10 14 3 18-5 7-17 5-19-7z" fill="#fff6ea" />
      {leaf(52, 36, -35)}
      {leaf(36, 62, 35)}
    </>
  );
}

function porridge(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#2f8f86" />
      <circle cx={50} cy={50} r={38} fill="#fff" />
      <circle cx={50} cy={50} r={34} fill="#e3b96c" />
      <circle cx={50} cy={52} r={30} fill="#f2d597" />
      {[
        [36, 68],
        [52, 76],
        [70, 64],
        [64, 30],
      ].map(([x, y]) => (
        <ellipse key={`${x}-${y}`} cx={x} cy={y} rx={3.4} ry={2.3} fill="#c49148" />
      ))}
    </>
  );
}

function main(): ReactNode {
  return (
    <>
      <rect x={3} y={14} width={94} height={78} rx={28} fill="#000" opacity={0.12} />
      <rect x={3} y={11} width={94} height={78} rx={28} fill="#2f5b8f" />
      <rect x={11} y={19} width={78} height={62} rx={21} fill="#e9b45c" />
      <path d="M24 36c10-14 34-10 37 5 2 12-10 18-19 14l-12 11-7-6 9-10c-8-2-11-8-8-14z" fill="#a9551b" />
      <circle cx={24} cy={67} r={4.5} fill="#f6e6c8" />
    </>
  );
}

function buckwheat(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#5b7f4b" />
      <circle cx={50} cy={50} r={37} fill="#fff" />
      <circle cx={50} cy={50} r={32} fill="#7a4d2c" />
      {[
        [30, 48],
        [48, 30],
        [62, 72],
        [44, 74],
      ].map(([x, y]) => (
        <circle key={`${x}-${y}`} cx={x} cy={y} r={2.6} fill="#a87446" />
      ))}
      {leaf(64, 58, 20)}
    </>
  );
}

function lentil(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#7a3f9c" />
      <circle cx={50} cy={50} r={37} fill="#c7601a" />
      <circle cx={50} cy={51.5} r={34} fill="#ec8d31" />
      <path d="M36 52q8-12 16 0t16-2" stroke="#fff3dd" strokeWidth={5} fill="none" strokeLinecap="round" />
      {leaf(46, 64, -15)}
    </>
  );
}

function syrniki(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#d95f7f" />
      <circle cx={50} cy={50} r={37} fill="#fff" />
      {[
        [37, 42],
        [62, 40],
        [50, 62],
      ].map(([x, y]) => (
        <circle key={`${x}-${y}`} cx={x} cy={y + 2} r={14} fill="#eab35a" stroke="#c27a2a" strokeWidth={3} />
      ))}
    </>
  );
}

function salad(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#fff" />
      <circle cx={50} cy={50} r={38} fill="#9ccc65" />
      <circle cx={50} cy={50} r={30} fill="#c5e1a5" />
      {leaf(40, 44, -30)}
      {leaf(58, 56, 40)}
      <circle cx={56} cy={42} r={5} fill="#e4572e" />
      <circle cx={44} cy={60} r={5} fill="#e4572e" />
    </>
  );
}

function generic(): ReactNode {
  return (
    <>
      <circle cx={50} cy={53} r={45} fill="#000" opacity={0.12} />
      <circle cx={50} cy={50} r={46} fill="#fff" />
      <circle cx={50} cy={50} r={37} fill="#eceff1" />
      <circle cx={50} cy={50} r={28} fill="#cfd8dc" />
      {leaf(48, 48, -20)}
    </>
  );
}

const KINDS: Record<DishKind, () => ReactNode> = {
  soup,
  porridge,
  main,
  buckwheat,
  lentil,
  syrniki,
  salad,
  generic,
};

export interface DishArtProps {
  kind?: DishKind;
  size?: number;
  className?: string;
}

/** A drawn plate by dish kind, decorative next to the dish name. */
export function DishArt({ kind = "generic", size = 52, className }: DishArtProps) {
  const draw = KINDS[kind] ?? generic;
  return (
    <svg
      className={className ? `kb-dish ${className}` : "kb-dish"}
      viewBox="0 0 100 100"
      width={size}
      height={size}
      aria-hidden="true"
      focusable="false"
    >
      {draw()}
    </svg>
  );
}

/** Maps an API `dish_type` to the closest drawn plate kind. */
export function dishKindOf(dishType: string | null | undefined): DishKind {
  switch ((dishType ?? "").toLowerCase()) {
    case "soup":
    case "first":
      return "soup";
    case "porridge":
    case "breakfast":
      return "porridge";
    case "main":
    case "second":
      return "main";
    case "salad":
    case "snack":
      return "salad";
    case "dessert":
    case "baking":
      return "syrniki";
    default:
      return "generic";
  }
}
