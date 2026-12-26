import { Children, useRef, type ReactNode } from "react";

/**
 * A horizontal strip of full-width rows. A finger swipes it; the button that
 * `children` puts into every row leads to the following one (and from the last
 * back to the first), so a mouse and a keyboard reach the options too.
 */
export function SwipeCards({
  label,
  count,
  children,
}: {
  label: string;
  /** Number of rows. */
  count: number;
  children: (nextButton: (index: number) => ReactNode) => ReactNode;
}) {
  const track = useRef<HTMLDivElement>(null);

  function show(index: number) {
    const element = track.current;
    const reduced = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    element?.scrollTo?.({ left: index * element.clientWidth, behavior: reduced ? "auto" : "smooth" });
  }

  const cards = Children.toArray(
    children((index) => (
      <button
        type="button"
        className="food-swipe__next"
        aria-label={`Следующий вариант, сейчас ${index + 1} из ${count}`}
        onClick={() => show((index + 1) % count)}
      >
        {index === 0 ? `ещё ${count - 1}` : `${index + 1}/${count}`}
        <span aria-hidden="true">›</span>
      </button>
    )),
  );
  return (
    <div className="food-swipe" role="group" aria-label={label}>
      <div className="food-swipe__track" ref={track}>
        {cards.map((card, index) => (
          <div key={index} className="food-swipe__card">
            {card}
          </div>
        ))}
      </div>
    </div>
  );
}
