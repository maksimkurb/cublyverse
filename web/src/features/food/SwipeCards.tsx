import { Children, type ReactNode } from "react";

/**
 * A horizontal strip of cards, one per screen width with the next one peeking
 * in from the side; the peeking neighbor shows that the strip can be swiped.
 * There are no dots under it.
 */
export function SwipeCards({ label, children }: { label: string; children: ReactNode }) {
  const cards = Children.toArray(children);
  return (
    <div className="food-swipe" role="group" aria-label={label}>
      <div className="food-swipe__track">
        {cards.map((card, index) => (
          <div key={index} className="food-swipe__card card food-slot">
            {card}
          </div>
        ))}
      </div>
    </div>
  );
}
