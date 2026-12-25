import { useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from "react";

import "./HeroHeader.css";
import "./kubi/tokens.css";

/**
 * Section header of the «Живой Куби» redesign: a coloured head with one main
 * thing and the big Kubi (or the dish photo) on the right, a white sheet
 * below it, and a sticky strip on top.
 *
 * On scroll the big visual shrinks and travels to a 44px object at the right
 * of the sticky strip while the strip title swaps to the short one. One rAF
 * per frame; only `transform` and `opacity` are written; the listener is
 * passive. With `prefers-reduced-motion` there is no travel, only the switch.
 */

const STRIP_H = 56;
const MINI = 44;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));
const mix = (a: number, b: number, t: number) => a + (b - a) * t;

/** From this width the hero sits in the coloured column under the navigation. */
export const WIDE_QUERY = "(min-width: 1100px)";

const wideQuery = () => (typeof window.matchMedia === "function" ? window.matchMedia(WIDE_QUERY) : null);

function watchWide(onChange: () => void): () => void {
  const query = wideQuery();
  query?.addEventListener?.("change", onChange);
  return () => query?.removeEventListener?.("change", onChange);
}

const isWide = () => wideQuery()?.matches ?? false;

/** Small phones: the visual gives way so the headline does not break inside words. */
const NARROW = "(max-width: 374px)";
const NARROW_SCALE = 0.72;

const narrowQuery = () => (typeof window.matchMedia === "function" ? window.matchMedia(NARROW) : null);

function watchNarrow(onChange: () => void): () => void {
  const query = narrowQuery();
  query?.addEventListener?.("change", onChange);
  return () => query?.removeEventListener?.("change", onChange);
}

const isNarrow = () => narrowQuery()?.matches ?? false;

export interface HeroHeaderProps {
  /** Strip title at scroll 0 (the section name). */
  title: string;
  /** Short title shown in the strip after the travel. */
  shortTitle?: ReactNode;
  /** The one main thing: a big Rubik headline. */
  heroTitle?: ReactNode;
  /** One supporting line under the headline. */
  heroText?: ReactNode;
  /** At most one or two full-width actions under the headline row. */
  actions?: ReactNode;
  /** Big visual in the hero (Kubi or a circular dish photo), rendered at `visualSize`. */
  visual: ReactNode;
  /** Width of the big visual in px (it shrinks to 44px in the strip). */
  visualSize?: number;
  /** Travelling exponent: higher finishes the move earlier (mocks use 1.3–3). */
  power?: number;
  /** Strip actions at scroll 0 (workspace switcher, icons); they fade out. */
  right?: ReactNode;
  /** Back/close button at the left of the strip. */
  back?: ReactNode;
  /** The big visual on its own centred row above the headline (recipe). */
  stacked?: boolean;
  /** Extra hero content below the headline and actions. */
  heroBottom?: ReactNode;
  /** Extra hero content above the headline (e.g. the week day strip). */
  heroTop?: ReactNode;
  className?: string;
  sheetClassName?: string;
  children: ReactNode;
}

export function HeroHeader({
  title,
  shortTitle,
  heroTitle,
  heroText,
  actions,
  visual,
  visualSize = 140,
  power = 1.6,
  right,
  back,
  heroTop,
  heroBottom,
  stacked = false,
  className,
  sheetClassName,
  children,
}: HeroHeaderProps) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const stripRef = useRef<HTMLDivElement | null>(null);
  const heroRef = useRef<HTMLDivElement | null>(null);
  const slotRef = useRef<HTMLDivElement | null>(null);
  const flyRef = useRef<HTMLDivElement | null>(null);
  const textRef = useRef<HTMLDivElement | null>(null);
  const titleRef = useRef<HTMLHeadingElement | null>(null);
  const shortRef = useRef<HTMLSpanElement | null>(null);
  const rightRef = useRef<HTMLSpanElement | null>(null);

  const drawRef = useRef<() => void>(() => {});
  // The side column does not scroll away, so nothing travels there.
  const wide = useSyncExternalStore(watchWide, isWide);
  const narrow = useSyncExternalStore(watchNarrow, isNarrow);
  const slotSize = narrow && !stacked ? Math.round(visualSize * NARROW_SCALE) : visualSize;

  useLayoutEffect(() => {
    const wrap = wrapRef.current;
    const fly = flyRef.current;
    const slot = slotRef.current;
    if (!wrap || !fly || !slot) {
      drawRef.current = () => {};
      // Opacities written while the header was narrow must not stick.
      for (const element of [textRef.current, titleRef.current, shortRef.current, rightRef.current]) {
        element?.removeAttribute("style");
      }
      return;
    }

    const reducedQuery =
      typeof window.matchMedia === "function" ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;
    let frame = 0;

    const show = (element: HTMLElement | null, opacity: number) => {
      if (element) {
        element.style.opacity = String(opacity);
      }
    };

    // Geometry is read on every frame: the hero moves when data arrives or the
    // text wraps, and reading rects before writing transforms costs no reflow.
    const draw = () => {
      frame = 0;
      const wrapRect = wrap.getBoundingClientRect();
      const stripRect = stripRef.current?.getBoundingClientRect();
      const heroRect = heroRef.current?.getBoundingClientRect();
      const slotRect = slot.getBoundingClientRect();
      const stripHeight = stripRect && stripRect.height > 0 ? stripRect.height : STRIP_H;
      const heroHeight = heroRect ? heroRect.bottom - wrapRect.top : 0;
      const travel = Math.max(120, heroHeight - 24 - stripHeight);
      // Measured from the wrapper, so a header lower on the page works too.
      const progress = clamp01(-wrapRect.top / travel);
      const reduced = reducedQuery?.matches ?? false;
      // Reduced motion: no travel, the object only switches places.
      const s = reduced ? (progress >= 1 ? 1 : 0) : progress;
      const x0 = slotRect.left;
      // Where the slot sits while the wrapper is not scrolled past.
      const y0 = reduced && s === 0 ? slotRect.top : slotRect.top - wrapRect.top + Math.max(0, wrapRect.top);
      const x1 = wrapRect.right - 20 - MINI;
      const y1 = (stripRect ? stripRect.top : 0) + stripHeight - STRIP_H + 6;
      const e = 1 - (1 - s) ** power;
      const scale = mix(slotSize, MINI, e) / visualSize;
      fly.style.transform = `translate3d(${mix(x0, x1, e)}px, ${mix(y0, y1, e)}px, 0) scale(${scale})`;
      show(textRef.current, 1 - clamp01((s - 0.12) / 0.3));
      show(titleRef.current, 1 - clamp01((s - 0.5) / 0.12));
      show(shortRef.current, clamp01((s - 0.62) / 0.16));
      const right = rightRef.current;
      if (right) {
        right.style.opacity = String(1 - clamp01((s - 0.35) / 0.2));
        right.style.visibility = s > 0.54 ? "hidden" : "visible";
      }
    };
    drawRef.current = draw;

    const onScroll = () => {
      if (!frame) {
        frame = requestAnimationFrame(draw);
      }
    };

    draw();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    const observer = typeof ResizeObserver === "function" ? new ResizeObserver(onScroll) : null;
    observer?.observe(wrap);
    return () => {
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      observer?.disconnect();
      if (frame) {
        cancelAnimationFrame(frame);
      }
    };
  }, [power, visualSize, slotSize, wide]);

  // New content moves the slot without resizing the wrapper.
  useLayoutEffect(() => {
    drawRef.current();
  });

  return (
    <div ref={wrapRef} className={className ? `kb-hero-wrap ${className}` : "kb-hero-wrap"}>
      {!wide && (
        <div ref={flyRef} className="kb-fly" style={{ width: visualSize }}>
          {visual}
        </div>
      )}

      <div ref={stripRef} className={back ? "kb-strip kb-strip--back" : "kb-strip"}>
        {back}
        <h1 ref={titleRef} className="kb-strip__title">
          {title}
        </h1>
        {shortTitle !== undefined && (
          <span ref={shortRef} className="kb-strip__short" aria-hidden="true">
            {shortTitle}
          </span>
        )}
        <span ref={rightRef} className="kb-strip__right">
          {right}
        </span>
      </div>

      <div ref={heroRef} className={stacked ? "kb-hero kb-hero--stacked" : "kb-hero"}>
        {heroTop}
        <div className="kb-hero__row">
          <div ref={textRef} className="kb-hero__text">
            {heroTitle !== undefined && <h2 className="kb-hero__title">{heroTitle}</h2>}
            {heroText !== undefined && <p className="kb-hero__line">{heroText}</p>}
          </div>
          <div ref={slotRef} className="kb-hero__slot" style={{ width: slotSize, height: slotSize }}>
            {wide && visual}
          </div>
        </div>
        {actions !== undefined && actions !== null && <div className="kb-hero__actions">{actions}</div>}
        {heroBottom}
      </div>

      <div className={sheetClassName ? `kb-sheet ${sheetClassName}` : "kb-sheet"}>{children}</div>
    </div>
  );
}

/** The one primary hero action button (52px, section accent). */
export function HeroButton({
  children,
  onClick,
  variant = "primary",
  type = "button",
  ariaLabel,
  loading,
  disabled,
}: {
  children: ReactNode;
  onClick?: () => void;
  variant?: "primary" | "ghost" | "white";
  type?: "button" | "submit";
  ariaLabel?: string;
  loading?: boolean;
  disabled?: boolean;
}) {
  return (
    <button
      type={type}
      className={`kb-btn kb-btn--${variant}`}
      onClick={onClick}
      aria-label={ariaLabel}
      disabled={disabled || loading}
    >
      {loading ? "…" : children}
    </button>
  );
}
