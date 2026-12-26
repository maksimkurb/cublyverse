import { useState, type CSSProperties } from "react";

import type { FoodPlanEntry } from "../../api/client";
import { DishArt } from "../../ui/kubi/Dish";
import { isPhotoPlaceholder } from "../../ui/photo";
import { collagePieces } from "./collage";
import { mealLabel } from "./week";

function Piece({ entry, style, onOpen }: { entry: FoodPlanEntry; style: CSSProperties; onOpen: () => void }) {
  const [broken, setBroken] = useState<string | null>(null);
  const url = entry.photo;
  return (
    <button type="button" className="food-collage__piece" style={style} aria-label={`${mealLabel(entry.slot)} на фото: ${entry.title}`} onClick={onOpen}>
      {isPhotoPlaceholder(url) || broken === url ? (
        <DishArt size={84} />
      ) : (
        <img src={url as string} alt="" draggable={false} onError={() => setBroken(url as string)} />
      )}
    </button>
  );
}

/** The dishes of a day side by side in slanted pieces; a tap opens the recipe. Fills its parent. */
export function DayCollage({ entries, ratio, onOpen }: { entries: ReadonlyArray<FoodPlanEntry>; ratio: number; onOpen: (entry: FoodPlanEntry) => void }) {
  const pieces = collagePieces(entries.length, ratio);
  return (
    <span className="food-collage" role="group" aria-label="Блюда дня">
      {entries.map((entry, index) => (
        <Piece key={`${entry.day}|${entry.slot}`} entry={entry} style={pieces[index]!} onOpen={() => onOpen(entry)} />
      ))}
    </span>
  );
}
