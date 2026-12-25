import { createContext, type ReactNode } from "react";

import { HeroHeader, type HeroHeaderProps } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";

import "../../ui/rows.css";
import "./food.css";

/** What the food shell puts around the main thing of every tab. */
export interface FoodChromeValue {
  /** The tab bar at the top of the sheet. */
  tabs: ReactNode;
  /** Presence and settings, at the right of the strip. */
  tools: ReactNode;
  /** Above the content of every tab (running timers). */
  top: ReactNode;
}

export const FoodChrome = createContext<FoodChromeValue>({ tabs: null, tools: null, top: null });

type FoodFrameProps = Partial<Omit<HeroHeaderProps, "children">> & { children: ReactNode };

/** Hero of a food tab with the shared tabs in the sheet below it. */
export function FoodFrame({ children, right, visual, title = "Покушать", ...hero }: FoodFrameProps) {
  return (
    <FoodChrome.Consumer>
      {(chrome) => (
        <HeroHeader
          {...hero}
          title={title}
          right={
            <>
              {right}
              {chrome.tools}
            </>
          }
          visual={visual ?? <Kubi app="food" mood="calm" fill={0.5} />}
          sheetClassName="food-sheet"
        >
          {chrome.tabs}
          {chrome.top}
          {children}
        </HeroHeader>
      )}
    </FoodChrome.Consumer>
  );
}
