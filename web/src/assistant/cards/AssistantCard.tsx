// The shared anatomy of every ready card of the assistant chat: a header band
// (icon, title, subtitle), a body of rows with optional section bands, and a
// footer bar of at most two equal buttons in one row. All styles live under
// `.cv-card*` in cards.css and use the app tokens.
//
// Every card says what it is (`state`, DESIGN_CODE §6): a question waiting for
// an answer, a done result, or read data. The title is worded to match.

import { useEffect, useRef, useState, type ComponentType, type ReactNode, type SVGProps } from "react";

import { Button } from "../../ui/controls";
import { IconCheck, IconClose } from "../../ui/icons";
import { IconQuestion, IconUndo } from "./stateIcons";

import "./cards.css";

type IconComponent = ComponentType<SVGProps<SVGSVGElement> & { size?: number }>;

/** Rows shown before the «Ещё N» row. */
export const CARD_ROW_LIMIT = 6;

export interface CardAction {
  label: string;
  onClick: () => void;
  /** The first action is the primary one by default, the second is outlined. */
  variant?: "primary" | "outline";
  loading?: boolean;
  disabled?: boolean;
}

/** How a finished card ended; the icon says it next to the title's words. */
export type DoneMark = "check" | "cancelled" | "undone";

/**
 * - `info`: read data under a noun title; the card picks its own icon.
 * - `ask`: nothing has changed yet, the title is a question.
 * - `done`: the title states what happened (or that nothing did).
 */
export type CardState =
  | { state: "info"; icon: IconComponent; mark?: never }
  | { state: "ask"; icon?: never; mark?: never }
  | { state: "done"; icon?: never; mark?: DoneMark };

const DONE_ICONS: Record<DoneMark, IconComponent> = {
  check: IconCheck,
  cancelled: IconClose,
  undone: IconUndo,
};

export type AssistantCardProps = CardState & {
  title: string;
  subtitle?: string;
  actions?: CardAction[];
  children?: ReactNode;
  /** Extra class for card-specific tweaks. */
  className?: string;
};

/** The title, once it changed after the card appeared (an answer, an undo). */
function useTitleAnnouncement(title: string): string {
  const seen = useRef(title);
  const [announcement, setAnnouncement] = useState("");
  useEffect(() => {
    if (seen.current !== title) {
      seen.current = title;
      setAnnouncement(title);
    }
  }, [title]);
  return announcement;
}

/** Header, body and the footer action bar. */
export function AssistantCard(props: AssistantCardProps) {
  const { title, subtitle, actions = [], children, className } = props;
  const buttons = actions.slice(0, 2);
  const mark = props.state === "done" ? (props.mark ?? "check") : undefined;
  const Icon = props.state === "info" ? props.icon : props.state === "ask" ? IconQuestion : DONE_ICONS[mark ?? "check"];
  const announcement = useTitleAnnouncement(title);
  return (
    <section className={className ? `cv-card ${className}` : "cv-card"} aria-label={title} data-state={props.state} data-mark={mark}>
      <span className="cv-sr-only" aria-live="polite">
        {announcement}
      </span>
      <header className="cv-card__head">
        <span className="cv-card__icon" aria-hidden="true">
          <Icon size={18} />
        </span>
        <span className="cv-card__heading">
          <span className="cv-card__title">{title}</span>
          {subtitle && <span className="cv-card__subtitle">{subtitle}</span>}
        </span>
      </header>
      {children !== undefined && children !== null && <div className="cv-card__body">{children}</div>}
      {buttons.length > 0 && (
        <footer className="cv-card__foot">
          {buttons.map((action, index) => (
            <Button
              key={action.label}
              variant={action.variant ?? (index === 0 ? "primary" : "outline")}
              loading={action.loading}
              disabled={action.disabled}
              onClick={action.onClick}
            >
              {action.label}
            </Button>
          ))}
        </footer>
      )}
    </section>
  );
}

/** One block of a card body: a section band or a row. */
export type CardBlock = { band: string } | { key: string; row: ReactNode };

/**
 * The rows of a card with their section bands. Only the first
 * `CARD_ROW_LIMIT` rows show at first; the «Ещё N» row expands the rest in
 * place. A band shows only when a row of its section shows.
 */
export function CardBody({ blocks, limit = CARD_ROW_LIMIT }: { blocks: CardBlock[]; limit?: number }) {
  const [open, setOpen] = useState(false);
  const total = blocks.filter((b) => "row" in b).length;
  const collapsed = !open && total > limit;
  let shown = 0;
  let band: string | null = null;
  const visible: ReactNode[] = [];
  for (const block of blocks) {
    if ("band" in block) {
      band = block.band;
      continue;
    }
    if (collapsed && shown >= limit) {
      break;
    }
    if (band !== null) {
      visible.push(
        <div className="cv-card__band" key={`band:${band}:${visible.length}`}>
          {band}
        </div>,
      );
      band = null;
    }
    shown += 1;
    visible.push(<div key={block.key}>{block.row}</div>);
  }
  return (
    <div className="cv-card__rows">
      {visible}
      {collapsed && (
        <button type="button" className="cv-card__more" aria-expanded={false} onClick={() => setOpen(true)}>
          Ещё {total - limit}
        </button>
      )}
    </div>
  );
}

export interface CardRowProps {
  lead?: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  /** Right side: a monospace quantity and/or a pill. */
  qty?: ReactNode;
  pill?: ReactNode;
  /** Extra line under the text: a progress bar and the like. */
  extra?: ReactNode;
  /** Bought or done: muted and struck through. */
  done?: boolean;
  onClick?: () => void;
}

/** One row: leading visual, title with a muted subtitle, trailing quantity and pill. */
export function CardRow({ done, onClick, ...rest }: CardRowProps) {
  const cls = done ? "cv-card__row cv-card__row--done" : "cv-card__row";
  return onClick ? (
    <button type="button" className={`${cls} cv-card__row--link`} onClick={onClick}>
      <CardRowInner {...rest} />
    </button>
  ) : (
    <div className={cls}>
      <CardRowInner {...rest} />
    </div>
  );
}

/** A row with its own interactive lead (a checkbox) next to the text. */
export function CheckRow({ check, done, ...rest }: Omit<CardRowProps, "onClick"> & { check: ReactNode }) {
  return (
    <div className={done ? "cv-card__row cv-card__row--done" : "cv-card__row"}>
      {check}
      <CardRowInner {...rest} />
    </div>
  );
}

function CardRowInner({ lead, title, subtitle, qty, pill, extra }: Omit<CardRowProps, "done" | "onClick">) {
  return (
    <>
      {lead}
      <span className="cv-card__text">
        <span className="cv-card__rowtitle">{title}</span>
        {subtitle ? <span className="cv-card__rowsub">{subtitle}</span> : null}
        {extra}
      </span>
      {(qty || pill) && (
        <span className="cv-card__end">
          {qty ? <span className="cv-card__qty">{qty}</span> : null}
          {pill}
        </span>
      )}
    </>
  );
}

export type PillTone = "ok" | "warn" | "danger" | "accent" | "muted";

const PILL_CLASS: Record<PillTone, string> = {
  ok: "badge badge--ok",
  warn: "badge badge--low",
  danger: "badge badge--danger",
  accent: "badge badge--high",
  muted: "badge",
};

/** A status pill built on the app's badge. */
export function CardPill({ tone = "muted", children }: { tone?: PillTone; children: ReactNode }) {
  return <span className={`${PILL_CLASS[tone]} cv-card__pill`}>{children}</span>;
}

const HEX = /^#[0-9a-f]{3,8}$/i;

function safeImage(url: string): string {
  return /^https?:\/\//i.test(url) ? url : "";
}

/**
 * Leading visual of a row: a 48 px round product photo when the item has
 * one (and it loads), else a colour circle, else nothing.
 */
export function CardThumb({ imageUrl, colorHex }: { imageUrl?: string; colorHex?: string }) {
  const [broken, setBroken] = useState(false);
  const src = imageUrl ? safeImage(imageUrl) : "";
  if (src && !broken) {
    return (
      <span className="cv-card__img" aria-hidden="true">
        <img src={src} alt="" loading="lazy" referrerPolicy="no-referrer" onError={() => setBroken(true)} />
      </span>
    );
  }
  if (colorHex && HEX.test(colorHex)) {
    return <span className="cv-card__dot" style={{ background: colorHex }} aria-hidden="true" />;
  }
  return null;
}

/** A thin progress bar; `value` is a share 0..1. */
export function CardBar({ value, label }: { value: number; label?: string }) {
  const share = Math.max(0, Math.min(1, value));
  return (
    <span className="cv-card__barwrap">
      <span className="cv-card__bar" role="presentation">
        <span className="cv-card__barfill" style={{ width: `${Math.round(share * 100)}%` }} />
      </span>
      {label ? <span className="cv-card__barlabel">{label}</span> : null}
    </span>
  );
}
