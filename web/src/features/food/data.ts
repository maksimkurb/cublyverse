import { useQueryClient, type QueryClient } from "@tanstack/react-query";

import type {
  FoodFeedbackPut,
  FoodMeal,
  FoodPlanCommentCreate,
  FoodPlanCooked,
  FoodPlanEntry,
  FoodPlanGenerate,
  FoodPlanMove,
  FoodPlanSet,
} from "../../api/client";
import { $api } from "../../api/query";

/** Refreshes every food query of every space; weeks and dialogs share the cache. */
function invalidateFood(queryClient: QueryClient): Promise<void> {
  return queryClient.invalidateQueries({
    predicate: (query) =>
      typeof query.queryKey[1] === "string" && (query.queryKey[1] as string).includes("/food/"),
  });
}

/** Shared settings of a food space (time zone, meals, servings). */
export function useFoodPrefs(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/prefs",
    { params: { path: { id: spaceId } } },
    { enabled: spaceId !== "" },
  );
}

/** Dishes of one week, Monday to Sunday. */
export function useFoodPlan(spaceId: string, week: string | null) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/plan",
    { params: { path: { id: spaceId }, query: week ? { week } : {} } },
    { enabled: spaceId !== "" && week !== null },
  );
}

/** Comments of one plan week, oldest first. */
export function useFoodComments(spaceId: string, week: string | null) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/plan/comments",
    { params: { path: { id: spaceId }, query: week ? { week } : {} } },
    { enabled: spaceId !== "" && week !== null },
  );
}

/** «Дома» rows matched to the standing dish, with the proposed write-off. */
export function useFoodWriteoff(spaceId: string, day: string, slot: FoodMeal, enabled: boolean) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/plan/{day}/{slot}/writeoff",
    { params: { path: { id: spaceId, day, slot } } },
    { enabled: spaceId !== "" && enabled },
  );
}

/** 409 payload of the food module: the code tells what happened. */
export interface FoodConflict {
  code: string;
  message?: string;
  current?: FoodPlanEntry | null;
}

/** Narrows a mutation failure to the food 409 payload. */
export function asFoodConflict(cause: unknown): FoodConflict | null {
  if (cause !== null && typeof cause === "object" && "code" in cause) {
    const code = (cause as { code?: unknown }).code;
    if (typeof code === "string") {
      return cause as FoodConflict;
    }
  }
  return null;
}

/** Deduplication id of a cooked mark, so a double tap never writes off twice. */
export function newOpId(): string {
  try {
    return crypto.randomUUID();
  } catch {
    return `op-${Date.now().toString(36)}-${Math.floor(Math.random() * 1e9).toString(36)}`;
  }
}

/** Fills the week with suggested dishes («Собрать неделю», «Собрать заново»). */
export function useGenerateFoodPlan() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/generate", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Puts a recipe into a slot or replaces the standing dish. */
export function useSetFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/plan/{day}/{slot}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Clears a slot; deleting a cooked dish turns its leftovers into dishes. */
export function useClearFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/plan/{day}/{slot}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Marks the entry cooked and writes the chosen rows off «Дома». */
export function useCookFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/cooked", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Marks the entry skipped; leftovers of a cooked dish become ordinary dishes. */
export function useSkipFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/skip", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Returns a cooked or skipped entry to planned; the write-off stays written off. */
export function useReopenFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/reopen", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Moves a skipped entry to an empty slot of its week or of the next one. */
export function useMoveFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/move", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Ranks replacement candidates for one slot; nothing is written. */
export function useSuggestFoodAlternatives() {
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/alternatives", {});
}

/** Replaces the caller's whole feedback row for a recipe. */
export function useSetFoodFeedback() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/recipes/{rid}/feedback", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Leaves a comment on a plan day. */
export function useCreateFoodComment() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/comments", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Deletes a plan comment; any member may delete any comment. */
export function useDeleteFoodComment() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/plan/comments/{cid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Request bodies the screens build; the server owns the rest. */
export type FoodGenerateBody = FoodPlanGenerate;
export type FoodSetBody = FoodPlanSet;
export type FoodCookedBody = FoodPlanCooked;
export type FoodMoveBody = FoodPlanMove;
export type FoodCommentBody = FoodPlanCommentCreate;
export type FoodFeedbackBody = FoodFeedbackPut;
