import { useLayoutEffect, useRef, type ReactNode } from "react";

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

export interface HeroHeaderProps {
  /** Strip title at scroll 0 (the section name). */
  title: string;
  /** Short title shown in the strip after the travel. */
  shortTitle?: ReactNode;
  /** The one main thing: a big Rubik headline. */
  heroTitle?: ReactNode;
  /** One supporting line under the headline. */
  heroText?: ReactNode;
  /** At most one or two actions under the text. */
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

  useLayoutEffect(() => {
    const wrap = wrapRef.current;
    const fly = flyRef.current;
    const slot = slotRef.current;
    if (!wrap || !fly || !slot) {
      return;
    }

    let geo = { x0: 0, y0: 0, travel: 200 };
    const measure = () => {
      const slotRect = slot.getBoundingClientRect();
      const stripRect = stripRef.current?.getBoundingClientRect();
      const heroRect = heroRef.current?.getBoundingClientRect();
      // Document-absolute start, converted back to a viewport position at
      // scroll 0 (the fly is fixed, so its coordinates are viewport ones).
      const x0 = slotRect.left;
      const y0 = slotRect.top + window.scrollY;
      const sheetTop =
        (heroRect ? heroRect.bottom + window.scrollY : slotRect.bottom + window.scrollY) - 24;
      const stripTop = stripRect ? stripRect.top + window.scrollY : 0;
      geo = { x0, y0, travel: Math.max(120, sheetTop - (stripTop + STRIP_H)) };
    };
    measure();

    const reduced =
      typeof window.matchMedia === "function"
        ? window.matchMedia("(prefers-reduced-motion: reduce)")
        : { matches: false, addEventListener: () => {}, removeEventListener: () => {} };
    let queued = false;

    const draw = () => {
      queued = false;
      const scrollY = window.scrollY;
      const s = clamp01(scrollY / geo.travel);
      const wrapRect = wrap.getBoundingClientRect();
      const stripRect = stripRef.current?.getBoundingClientRect();
      const x1 = wrapRect.right - 20 - MINI;
      const y1 = (stripRect ? stripRect.top : 0) + 6;
      if (reduced.matches) {
        // No travel: the big visual stays with the hero (scrolling away),
        // the strip shows the mini one — a plain switch.
        const done = s >= 1;
        fly.style.transform = `translate3d(${geo.x0}px, ${geo.y0 - scrollY}px, 0) scale(1)`;
        fly.style.opacity = done ? "0" : "1";
        if (textRef.current) {
          textRef.current.style.opacity = done ? "0" : "1";
        }
        if (titleRef.current) {
          titleRef.current.style.opacity = done ? "0" : "1";
        }
        if (shortRef.current) {
          shortRef.current.style.opacity = done ? "1" : "0";
        }
        if (rightRef.current) {
          rightRef.current.style.opacity = done ? "0" : "1";
          rightRef.current.style.visibility = done ? "hidden" : "visible";
        }
        return;
      }
      const p = s;
      const e = 1 - (1 - p) ** power;
      const scale = mix(visualSize, MINI, e) / visualSize;
      fly.style.transform = `translate3d(${mix(geo.x0, x1, e)}px, ${mix(geo.y0, y1, e)}px, 0) scale(${scale})`;
      fly.style.opacity = "1";
      if (textRef.current) {
        textRef.current.style.opacity = String(1 - clamp01((s - 0.12) / 0.3));
      }
      if (titleRef.current) {
        titleRef.current.style.opacity = String(1 - clamp01((s - 0.5) / 0.12));
      }
      if (shortRef.current) {
        shortRef.current.style.opacity = String(clamp01((s - 0.62) / 0.16));
      }
      if (rightRef.current) {
        rightRef.current.style.opacity = String(1 - clamp01((s - 0.35) / 0.2));
        rightRef.current.style.visibility = s > 0.54 ? "hidden" : "visible";
      }
    };

    const onScroll = () => {
      if (!queued) {
        queued = true;
        requestAnimationFrame(draw);
      }
    };
    const onResize = () => {
      measure();
      draw();
    };

    draw();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onResize);
    };
  }, [power, visualSize]);

  return (
    <div ref={wrapRef} className={className ? `kb-hero-wrap ${className}` : "kb-hero-wrap"}>
      <div ref={flyRef} className="kb-fly" style={{ width: visualSize }}>
        {visual}
      </div>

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

      <div ref={heroRef} className="kb-hero">
        {heroTop}
        <div className="kb-hero__row">
          <div ref={textRef} className="kb-hero__text">
            {heroTitle !== undefined && <h2 className="kb-hero__title">{heroTitle}</h2>}
            {heroText !== undefined && <p className="kb-hero__line">{heroText}</p>}
            {actions !== undefined && <div className="kb-hero__actions">{actions}</div>}
          </div>
          <div ref={slotRef} className="kb-hero__slot" style={{ width: visualSize, height: visualSize }} />
        </div>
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
