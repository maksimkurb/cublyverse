import { Children, useRef, useState, type ReactNode } from "react";

/**
 * A horizontal strip of cards, one per screen width with the next one peeking
 * in; swipe (or tap a dot) to look through them.
 */
export function SwipeCards({ label, children }: { label: string; children: ReactNode }) {
  const track = useRef<HTMLDivElement | null>(null);
  const [active, setActive] = useState(0);
  const cards = Children.toArray(children);

  function offsets(node: HTMLDivElement): number[] {
    const max = node.scrollWidth - node.clientWidth;
    return Array.from(node.children, (child) => Math.min((child as HTMLElement).offsetLeft, max));
  }

  function onScroll() {
    const node = track.current;
    if (!node) {
      return;
    }
    const distances = offsets(node).map((left) => Math.abs(left - node.scrollLeft));
    setActive(distances.indexOf(Math.min(...distances)));
  }

  function show(index: number) {
    const node = track.current;
    if (node) {
      node.scrollTo({ left: offsets(node)[index], behavior: "smooth" });
    }
  }

  return (
    <div className="food-swipe" role="group" aria-label={label}>
      <div className="food-swipe__track" ref={track} onScroll={onScroll}>
        {cards.map((card, index) => (
          <div key={index} className="food-swipe__card card food-slot">
            {card}
          </div>
        ))}
      </div>
      <div className="food-swipe__dots">
        {cards.map((_, index) => (
          <button
            key={index}
            type="button"
            className="food-swipe__dot"
            aria-label={`Карточка ${index + 1} из ${cards.length}`}
            aria-current={index === active}
            onClick={() => show(index)}
          />
        ))}
      </div>
    </div>
  );
}
