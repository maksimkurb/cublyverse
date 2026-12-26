// Tool name → ready card. The chat registers one renderer per name; while the
// call runs, when the call failed, when the result cannot be read, or when a
// card cannot be built from it, the renderer shows the plain text step.

import { Component, type ComponentType, type ReactNode } from "react";
import type { ToolCallMessagePartComponent, ToolCallMessagePartProps } from "@assistant-ui/react";

import { ProjectCard, ProjectList, StockChange, StockCheck, ItemList, WishAdded, WishList } from "./craftCards";
import { isRec, toolResult, type Rec } from "./shapes";
import { UnreadableResult, type ToolCardProps } from "./env";
import { PantryList, PantryUpdate, PlanWeek, RecipeCard, RecipeList, ShoppingList } from "./foodCards";
import { ProfileToken } from "./profileCards";
import { ActionDone, ReminderCard, ReminderList } from "./reminderCards";

/** Tools that have a ready card, and what draws it. */
export const TOOL_CARDS: Readonly<Record<string, ComponentType<ToolCardProps>>> = {
  craft_stock_check: StockCheck,
  craft_wishlist_add: WishAdded,
  craft_wishlist_add_many: WishAdded,
  craft_wishlist_list: WishList,
  craft_inventory_list: ItemList,
  craft_catalog_search: ItemList,
  craft_stock_adjust: StockChange,
  craft_stock_set: StockChange,
  craft_stock_remove: StockChange,
  craft_project_get: ProjectCard,
  craft_project_list: ProjectList,
  craft_project_create: ProjectList,
  reminders_create: ReminderCard,
  reminders_update: ReminderCard,
  reminders_get: ReminderCard,
  reminders_list: ReminderList,
  reminders_complete: ActionDone,
  reminders_delete: ActionDone,
  food_recipe_search: RecipeList,
  food_recipe_get: RecipeCard,
  food_plan_get: PlanWeek,
  food_plan_suggest: PlanWeek,
  food_shopping_list: ShoppingList,
  food_pantry_list: PantryList,
  food_pantry_update: PantryUpdate,
  profile_token_create: ProfileToken,
};

/** A card that throws on odd data must not take the chat down: it falls back to the text step. */
class CardBoundary extends Component<{ fallback: ReactNode; children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: unknown) {
    if (!(error instanceof UnreadableResult)) {
      console.error("assistant card", error);
    }
  }

  render() {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}

/** Arguments of the call as an object (they are `{}` while empty). */
function argsOf(args: unknown): Rec {
  return isRec(args) ? args : {};
}

/** Builds the renderer of one tool: the card when the result is ready and readable, else the text step. */
export function makeCardRenderer(Card: ComponentType<ToolCardProps>, Fallback: ToolCallMessagePartComponent): ToolCallMessagePartComponent {
  return function CardToolRenderer(props: ToolCallMessagePartProps) {
    const step = <Fallback {...props} />;
    if (props.status.type !== "complete" || props.isError) {
      return step;
    }
    const data = toolResult(props.result);
    if (!data) {
      return step;
    }
    return (
      <CardBoundary fallback={step}>
        <Card toolName={props.toolName} args={argsOf(props.args)} data={data} />
      </CardBoundary>
    );
  };
}

/** The `by_name` map of the tool renderers of the thread. */
export function cardRenderers(Fallback: ToolCallMessagePartComponent): Record<string, ToolCallMessagePartComponent> {
  return Object.fromEntries(Object.entries(TOOL_CARDS).map(([name, Card]) => [name, makeCardRenderer(Card, Fallback)]));
}
