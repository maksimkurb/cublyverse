import { useCallback, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from "react";

import { attachHeroSnap, heroRest, type HeroPosition } from "./heroSnap";
import { KUBI_SIZE } from "./kubi/Kubi";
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
 * The visual is positioned inside the sticky strip, not fixed to the screen:
 * the overscroll bounce moves the strip but is not reported to scripts.
 *
 * A page let go half way scrolls on to one of the two states (heroSnap.ts).
 *
 * `cover` is the same header for a photo: it fills the whole width (under the
 * strip when nothing stands above it), its lower edge follows the headline and
 * it shrinks up and to the right into the same 44px object. From 640px the
 * photo is a rounded card between the margins, below the strip. With `fold` it
 * goes nowhere: it closes to its own middle and the strip keeps its actions. On
 * a phone the white sheet lies over the lower edge of that photo.
 *
 * `above` is a row over the strip that scrolls away (the tabs of a section).
 * With `pinned` that row sticks to the top instead of the strip: the strip
 * scrolls away too, and a visual that is not a photo just stays in the hero.
 */

const STRIP_H = 56;
const MINI = 44;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));
const mix = (a: number, b: number, t: number) => a + (b - a) * t;

/** From this width the navigation is a side menu (AppShell.css). */
export const WIDE_QUERY = "(min-width: 860px)";

/** Small phones: the visual gives way so the headline does not break inside words. */
const NARROW = "(max-width: 374px)";
const NARROW_SCALE = 0.72;

/** From this width the photo is a rounded card between the page margins. */
const CARD = "(min-width: 640px)";
const CARD_RADIUS = 20;

const isShown = (node: ReactNode) => node !== undefined && node !== null && node !== false;

/** Whether a media query matches, kept up to date. */
export function useMedia(query: string): boolean {
  const list = () => (typeof window.matchMedia === "function" ? window.matchMedia(query) : null);
  return useSyncExternalStore(
    useCallback(
      (onChange) => {
        const media = typeof window.matchMedia === "function" ? window.matchMedia(query) : null;
        media?.addEventListener?.("change", onChange);
        return () => media?.removeEventListener?.("change", onChange);
      },
      [query],
    ),
    () => list()?.matches ?? false,
  );
}

export interface HeroHeaderProps {
  /** Strip title at scroll 0 (the section name). */
  title: string;
  /** Short title shown in the strip after the travel. */
  shortTitle?: ReactNode;
  /** The one main thing: a big Rubik headline. With `cover` and neither headline nor line the photo stands alone. */
  heroTitle?: ReactNode;
  /** One supporting line under the headline. */
  heroText?: ReactNode;
  /** At most one or two full-width actions under the headline row. */
  actions?: ReactNode;
  /** Big visual in the hero (Kubi or a circular dish photo; null: none), rendered at `visualSize`. */
  visual: ReactNode;
  /** Width of the big visual in px (it shrinks to 44px in the strip). */
  visualSize?: number;
  /** Travelling exponent: higher finishes the move earlier (mocks use 1.3–3). */
  power?: number;
  /** Strip actions at scroll 0 (workspace switcher, icons); they fade out. */
  right?: ReactNode;
  /** Back/close button at the left of the strip. */
  back?: ReactNode;
  /**
   * Full-width photo instead of the round visual: height / width of the box.
   * `visual` must fill its parent.
   */
  cover?: number;
  /** The `cover` closes to its middle on scroll instead of travelling to the strip. */
  fold?: boolean;
  /** Small object at the right of the headline while `cover` shows the photo. */
  aside?: ReactNode;
  /** The big visual on its own centred row above the headline (recipe). */
  stacked?: boolean;
  /** Extra hero content below the headline and actions. */
  heroBottom?: ReactNode;
  /** Extra hero content above the headline. */
  heroTop?: ReactNode;
  /** A row above the strip that scrolls away with the page (section tabs). */
  above?: ReactNode;
  /**
   * The row that sticks to the top instead of the strip (the days of a week).
   * Choosing something in it while the head is collapsed starts its content
   * from the top.
   */
  pinned?: ReactNode;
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
  visualSize = KUBI_SIZE,
  power = 1.6,
  right,
  back,
  heroTop,
  above,
  pinned,
  heroBottom,
  stacked = false,
  cover,
  fold = false,
  aside,
  className,
  sheetClassName,
  children,
}: HeroHeaderProps) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const stripRef = useRef<HTMLDivElement | null>(null);
  const heroRef = useRef<HTMLDivElement | null>(null);
  const slotRef = useRef<HTMLDivElement | null>(null);
  const sheetRef = useRef<HTMLDivElement | null>(null);
  const flyRef = useRef<HTMLDivElement | null>(null);
  const textRef = useRef<HTMLDivElement | null>(null);
  const titleRef = useRef<HTMLHeadingElement | null>(null);
  const shortRef = useRef<HTMLSpanElement | null>(null);
  const rightRef = useRef<HTMLSpanElement | null>(null);

  const capRef = useRef<HTMLDivElement | null>(null);
  const pinRef = useRef<HTMLDivElement | null>(null);

  const drawRef = useRef<() => void>(() => {});
  const measureRef = useRef<() => HeroPosition | null>(() => null);
  const narrow = useMedia(NARROW);
  const card = useMedia(CARD);
  const covered = cover !== undefined;
  // Nothing stands above the photo: on a phone it starts at the top edge, under the strip.
  const pins = isShown(pinned);
  const overlay = covered && !card && !isShown(heroTop) && !isShown(above) && !isShown(pinned);
  // The photo says it all: no headline row under it.
  const bare = covered && heroTitle === undefined && heroText === undefined;
  // The last thing in the head is a folding photo: it goes under the sheet.
  const under = fold && bare && !card && !actions && !heroBottom;
  // The strip scrolls away: the photo is held by an element that does not.
  const held = under || (pins && covered);
  // There is no strip to travel to.
  const still = pins && !covered;
  const plain = !isShown(visual);
  const empty = plain && heroTitle === undefined && heroText === undefined;
  // Without a visual the text takes the whole width; the slot only marks a place.
  const compact = !covered && visualSize < 96;
  const slotSize = plain ? 0 : narrow && !stacked && !compact ? Math.round(visualSize * NARROW_SCALE) : visualSize;

  useLayoutEffect(() => {
    const wrap = wrapRef.current;
    const fly = flyRef.current;
    const slot = slotRef.current;
    if (!wrap || !slot) {
      drawRef.current = () => {};
      measureRef.current = () => null;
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

    // The screen height taken by the row that sticks, with the safe area.
    const barHeight = () =>
      (capRef.current?.offsetHeight ?? 0) + ((pins ? pinRef.current : stripRef.current)?.offsetHeight || STRIP_H);
    // The scroll that brings the white sheet under that row.
    const travelOf = (heroHeight: number) => Math.max(120, heroHeight - (under ? 28 : 24) - barHeight());

    // Geometry is read on every frame: the hero moves when data arrives or the
    // text wraps, and reading rects before writing transforms costs no reflow.
    const draw = () => {
      frame = 0;
      if (!fly) {
        return;
      }
      const wrapRect = wrap.getBoundingClientRect();
      const stripRect = stripRef.current?.getBoundingClientRect();
      const heroRect = heroRef.current?.getBoundingClientRect();
      const slotRect = slot.getBoundingClientRect();
      const stripHeight = stripRect && stripRect.height > 0 ? stripRect.height : STRIP_H;
      const stripTop = stripRect?.top ?? 0;
      const heroHeight = heroRect ? heroRect.bottom - wrapRect.top : 0;
      const travel = travelOf(heroHeight);
      // Measured from the wrapper, so a header lower on the page works too.
      const progress = clamp01(-wrapRect.top / travel);
      const reduced = reducedQuery?.matches ?? false;
      // Reduced motion: no travel, the object only switches places.
      const s = reduced ? (progress >= 1 ? 1 : 0) : progress;
      const right = rightRef.current;
      // The visual is placed relative to its sticky parent, the rects to the screen.
      const origin = fly.parentElement?.getBoundingClientRect();
      const originX = origin?.left ?? 0;
      const originY = origin?.top ?? 0;
      const y1 = stripTop + stripHeight - STRIP_H + 6;
      if (covered) {
        const W = slotRect.width;
        const H = Math.min(slotRect.height, W);
        if (W === 0 || H === 0) {
          return;
        }
        const scrolled = Math.max(0, -wrapRect.top);
        if (fold) {
          // The lower edge follows the finger, the upper one comes down to it
          // and both meet under the strip; the middle of the photo stays put.
          const pinRect = pins ? pinRef.current?.getBoundingClientRect() : undefined;
          const stripBottom = pinRect?.bottom ?? stripTop + stripHeight;
          const covers = under && sheetRef.current ? Math.max(0, slotRect.bottom - sheetRef.current.getBoundingClientRect().top) : 0;
          const seen = H - covers;
          // The pinned row stands right on the photo, so what is left between
          // that row and the sheet is what the photo fills.
          const q = pinRect
            ? clamp01(1 - (slotRect.top + seen - Math.max(slotRect.top, stripBottom)) / Math.max(1, seen))
            : clamp01(scrolled / Math.max(1, slotRect.top + seen + scrolled - stripBottom));
          // Reduced motion: the photo scrolls away under the strip like the rest.
          const cutTop = reduced ? Math.max(0, stripBottom - slotRect.top) : (seen * q) / 2;
          const cutBottom = reduced ? 0 : cutTop;
          const y = reduced ? slotRect.top : slotRect.bottom - H + cutBottom;
          fly.style.width = `${W}px`;
          fly.style.height = `${H}px`;
          fly.style.transform = `translate3d(${slotRect.left - originX}px, ${y - originY}px, 0)`;
          fly.style.clipPath = `inset(${Math.min(cutTop, H)}px 0 ${cutBottom}px round ${card ? CARD_RADIUS : 0}px)`;
          fly.style.visibility = q === 1 ? "hidden" : "visible";
          if (!pins) {
            show(titleRef.current, 1 - clamp01((q - 0.7) / 0.12));
            show(shortRef.current, clamp01((q - 0.84) / 0.16));
          }
          return;
        }
        // The photo loses height at the speed of the finger, so its lower edge
        // stays on the headline until it docks.
        const bottom0 = slotRect.top + H + scrolled;
        const linear = clamp01(scrolled / Math.max(1, bottom0 - y1 - MINI));
        const q = reduced ? (linear >= 1 ? 1 : 0) : linear;
        const top = reduced && q === 0 ? slotRect.top : mix(slotRect.top + scrolled, y1, q);
        const w = mix(W, MINI, q);
        const h = mix(H, MINI, q);
        const crop = mix(W, H, q);
        const k = w / crop;
        const centre = mix(slotRect.right, wrapRect.right - 20, q) - w / 2;
        fly.style.width = `${W}px`;
        fly.style.height = `${H}px`;
        fly.style.transform = `translate3d(${centre - (W / 2) * k - originX}px, ${top + h / 2 - (H / 2) * k - originY}px, 0) scale(${k})`;
        const radius = mix(card ? CARD_RADIUS : 0, w * 0.5, clamp01(q * 1.2));
        fly.style.clipPath =
          q === 0 && !card ? "none" : `inset(${Math.max(0, (H - h / k) / 2)}px ${(W - crop) / 2}px round ${radius / k}px)`;
        wrap.style.setProperty("--kb-plate", overlay ? String(1 - clamp01(q / 0.3)) : "0");
        const textRect = textRef.current?.getBoundingClientRect();
        const passed = textRect ? clamp01((y1 + MINI + 8 - textRect.top) / Math.max(1, textRect.height * 0.7)) : 0;
        show(titleRef.current, overlay ? 0 : 1 - clamp01((passed - 0.5) / 0.2));
        show(shortRef.current, clamp01((passed - 0.75) / 0.25));
        if (right) {
          // Over the photo the buttons leave with their discs.
          const gone = overlay ? clamp01(q / 0.3) : clamp01((q - 0.5) / 0.25);
          right.style.opacity = String(1 - gone);
          right.style.visibility = gone === 1 ? "hidden" : "visible";
        }
        return;
      }
      const x0 = slotRect.left;
      // Where the slot sits while the wrapper is not scrolled past.
      const y0 = reduced && s === 0 ? slotRect.top : slotRect.top - wrapRect.top + Math.max(0, wrapRect.top);
      const x1 = wrapRect.right - 20 - MINI;
      const e = 1 - (1 - s) ** power;
      const scale = mix(slotSize, MINI, e) / visualSize;
      fly.style.transform = `translate3d(${mix(x0, x1, e) - originX}px, ${mix(y0, y1, e) - originY}px, 0) scale(${scale})`;
      show(textRef.current, 1 - clamp01((s - 0.12) / 0.3));
      show(titleRef.current, 1 - clamp01((s - 0.5) / 0.12));
      show(shortRef.current, clamp01((s - 0.62) / 0.16));
      if (right) {
        // Nothing lands in the corner without a visual: the buttons stay.
        right.style.opacity = plain ? "1" : String(1 - clamp01((s - 0.35) / 0.2));
        right.style.visibility = !plain && s > 0.54 ? "hidden" : "visible";
      }
      if (shortRef.current) {
        shortRef.current.style.right = plain && right ? `${right.offsetWidth + 20}px` : "";
      }
    };
    drawRef.current = draw;

    const onScroll = () => {
      if (!frame) {
        frame = requestAnimationFrame(draw);
      }
    };

    // Opacities written before the row was pinned must not stick.
    if (pins) {
      for (const element of [textRef.current, titleRef.current, rightRef.current]) {
        element?.removeAttribute("style");
      }
    }

    const measure = () => {
      const heroRect = heroRef.current?.getBoundingClientRect();
      if (!heroRect || heroRect.height === 0) {
        return null;
      }
      const top = wrap.getBoundingClientRect().top;
      const heroHeight = heroRect.bottom - top;
      return {
        scrolled: -top,
        travel: travelOf(heroHeight),
        reach: document.documentElement.scrollHeight - window.innerHeight - window.scrollY - top,
        fits: heroHeight <= window.innerHeight,
      };
    };

    measureRef.current = measure;

    draw();
    const detachSnap = attachHeroSnap(measure, () => reducedQuery?.matches ?? false);
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    const observer = typeof ResizeObserver === "function" ? new ResizeObserver(onScroll) : null;
    observer?.observe(wrap);
    return () => {
      detachSnap();
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      observer?.disconnect();
      if (frame) {
        cancelAnimationFrame(frame);
      }
    };
  }, [power, visualSize, slotSize, covered, overlay, card, bare, fold, under, pins, held, still, plain]);

  // New content moves the slot without resizing the wrapper.
  useLayoutEffect(() => {
    drawRef.current();
  });

  // The head of the chosen day is taller or shorter: after it is drawn the
  // page goes to where its content starts.
  const onPinnedClick = () => {
    const before = measureRef.current();
    if (!before || heroRest(before) !== "collapsed") {
      return;
    }
    requestAnimationFrame(() => {
      const at = measureRef.current();
      if (at) {
        window.scrollTo(0, window.scrollY - at.scrolled + at.travel);
      }
    });
  };

  const wrapClass = ["kb-hero-wrap", covered && "kb-hero-wrap--cover", bare && "kb-hero-wrap--bare", fold && "kb-hero-wrap--fold", under && "kb-hero-wrap--under", overlay && "kb-hero-wrap--overlay", isShown(above) && "kb-hero-wrap--above", pins && "kb-hero-wrap--pinned", className];
  const fly = !still && (
    // The key resets the inline geometry when the photo arrives or goes away.
    <div key={covered ? "cover" : "fly"} ref={flyRef} className="kb-fly" style={covered ? undefined : { width: visualSize }}>
      {visual}
    </div>
  );
  const pin = isShown(pinned) && (
    <div ref={pinRef} className="kb-pin" onClick={onPinnedClick}>
      {pinned}
    </div>
  );
  return (
    <div ref={wrapRef} className={wrapClass.filter(Boolean).join(" ")}>
      {/* Sticks like the strip, but the sheet is drawn over it. */}
      {held && <div className="kb-under">{fly}</div>}
      {/* Keeps the safe area coloured while rows scroll under it. */}
      {(isShown(above) || pins) && (
        <div className="kb-cap">
          <div ref={capRef} />
        </div>
      )}
      {isShown(above) && <div className="kb-above">{above}</div>}
      <div ref={stripRef} className={back ? "kb-strip kb-strip--back" : "kb-strip"}>
        {/* The photo sits above the strip colour and below its buttons, Kubi above both. */}
        {!held && fly}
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

      {pin}
      <div ref={heroRef} className={["kb-hero", stacked && "kb-hero--stacked", empty && "kb-hero--empty", plain && "kb-hero--plain", compact && "kb-hero--compact"].filter(Boolean).join(" ")}>
        {heroTop}
        {covered && (
          <div ref={slotRef} className="kb-hero__cover" style={{ aspectRatio: String(1 / cover) }}>
          </div>
        )}
        {!bare && !empty && <div className="kb-hero__row">
          <div ref={textRef} className="kb-hero__text">
            {heroTitle !== undefined && <h2 className="kb-hero__title">{heroTitle}</h2>}
            {heroText !== undefined && <p className="kb-hero__line">{heroText}</p>}
          </div>
          {covered ? (
            aside
          ) : (
            <div ref={slotRef} className="kb-hero__slot" style={{ width: slotSize, height: slotSize }}>
              {still && visual}
            </div>
          )}
        </div>}
        {actions !== undefined && actions !== null && <div className="kb-hero__actions">{actions}</div>}
        {heroBottom}
      </div>

      <div ref={sheetRef} className={sheetClassName ? `kb-sheet ${sheetClassName}` : "kb-sheet"}>{children}</div>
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
