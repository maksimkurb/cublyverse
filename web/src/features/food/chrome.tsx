import { createContext, type ReactNode } from "react";

import { HeroHeader, type HeroHeaderProps } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";

import "../../ui/rows.css";
import "./food.css";

/** What the food shell puts around the main thing of every tab. */
export interface FoodChromeValue {
  /** Name of the open tab: the title of a tab without its own. */
  title: string;
  /** The tabs of the section: the top row of the screen, scrolls away. */
  tabs: ReactNode;
  /** Presence and settings, at the right of the strip. */
  tools: ReactNode;
  /** Above the content of every tab (running timers). */
  top: ReactNode;
}

export const FoodChrome = createContext<FoodChromeValue>({ title: "Покушать", tabs: null, tools: null, top: null });

/** Kubi is small on every food tab: the room belongs to the dishes and lists. */
export const FOOD_KUBI_SIZE = 64;

type FoodFrameProps = Partial<Omit<HeroHeaderProps, "children">> & {
  /** States and offers of the tab, in one block with the running timers. */
  notices?: ReactNode;
  children: ReactNode;
};

/** Hero of a food tab under the shared tabs: section, then its head, then the content. */
export function FoodFrame({ children, notices, right, visual, visualSize = FOOD_KUBI_SIZE, title, ...hero }: FoodFrameProps) {
  return (
    <FoodChrome.Consumer>
      {(chrome) => (
        <HeroHeader
          {...hero}
          above={chrome.tabs}
          title={title ?? chrome.title}
          right={
            <>
              {right}
              {chrome.tools}
            </>
          }
          visualSize={visualSize}
          visual={visual !== undefined ? visual : <Kubi app="food" mood="calm" fill={0.5} size={FOOD_KUBI_SIZE} />}
          sheetClassName="food-sheet"
        >
          <div className="kb-stack">
            {chrome.top}
            {notices}
          </div>
          {children}
        </HeroHeader>
      )}
    </FoodChrome.Consumer>
  );
}
