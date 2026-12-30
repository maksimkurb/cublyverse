import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback } from "react";

import { foodQueryPredicate, markFoodMutation } from "./stream";

import type {
  FoodFeedbackPut,
  FoodMeal,
  FoodMemberPrefsPatch,
  FoodOwnRecipeCreate,
  FoodOwnRecipeUpdate,
  FoodPantryAdjust,
  FoodPantryCreate,
  FoodPantryPatch,
  FoodPlanCommentCreate,
  FoodPlanCooked,
  FoodPlanEntry,
  FoodPlanGenerate,
  FoodPlanMove,
  FoodPlanSet,
  FoodPrefsPatch,
  FoodProposalApply,
  FoodRecipeCard,
  FoodRecipeList,
  FoodShoppingBoughtPut,
  FoodShoppingList,
  FoodShoppingManualAdjust,
  FoodShoppingManualBatch,
  FoodShoppingOverridePut,
} from "../../api/client";
import { LIVE_QUERY } from "../../api/live";
import { $api } from "../../api/query";

/** Refreshes every food query of every space; weeks and dialogs share the cache. */
function invalidateFood(queryClient: QueryClient): Promise<void> {
  // Our own mutation: its stream echo must not toast (F8-5).
  markFoodMutation();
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

/** Personal settings of the caller: allergies, remembered notes, notifications. */
export function useMyFoodPrefs(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/prefs/me",
    { params: { path: { id: spaceId } } },
    { enabled: spaceId !== "" },
  );
}

/** Reads the caller's settings from the server, past the cache. */
export function useFetchMyFoodPrefs() {
  const queryClient = useQueryClient();
  return useCallback(
    (spaceId: string) =>
      queryClient.fetchQuery({
        ...$api.queryOptions("get", "/workspaces/{id}/food/prefs/me", { params: { path: { id: spaceId } } }),
        staleTime: 0,
      }),
    [queryClient],
  );
}

/** Changes shared settings; absent fields stay as they are. */
export function useUpdateFoodPrefs() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/workspaces/{id}/food/prefs", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Changes the caller's own settings; nobody else's can be changed. */
export function useUpdateMyFoodPrefs() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/workspaces/{id}/food/prefs/me", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Ingredient dictionary lookup for the «не ем» / «не люблю» pickers. */
export function useFoodIngredients(spaceId: string, q: string, enabled = true) {
  const query = q.trim();
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/ingredients",
    { params: { path: { id: spaceId }, query: { q: query, limit: 20 } } },
    { enabled: spaceId !== "" && enabled && query !== "" },
  );
}

/** Forgets one remembered note of the caller. */
export function useDeleteMyFoodNote() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/prefs/me/notes/{nid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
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

/** One page of the catalogue search; the screen accumulates pages itself. */
export function useFoodSearch(
  spaceId: string,
  query: {
    q?: string;
    cuisine?: string;
    max_min?: number;
    labels?: string;
    meal?: FoodMeal;
    all_equipment?: boolean;
    have_min?: number;
    favorites_only?: boolean;
    rated_by_me?: boolean;
    mine?: boolean;
    sort?: "random";
    seed?: number;
    cursor?: string;
    limit?: number;
  },
  enabled: boolean,
) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/recipes",
    { params: { path: { id: spaceId }, query } },
    { enabled: spaceId !== "" && enabled },
  );
}

/** Full recipe card, fetched once: portions are scaled on the client. */
export function useFoodRecipe(spaceId: string, recipeId: string | null) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/recipes/{rid}",
    { params: { path: { id: spaceId, rid: recipeId ?? "" } } },
    {
      enabled: spaceId !== "" && recipeId !== null,
      // Step markup is written in the background after the first open, so a
      // card loaded before it landed is re-read a few times until it is there.
      refetchInterval: (query) => {
        const steps = query.state.data?.steps ?? [];
        const pending = steps.length > 0 && steps.some((step) => step.text_annotated === null);
        return pending && query.state.dataUpdateCount < 12 ? 5000 : false;
      },
    },
  );
}

/** Adds a hand-written recipe of the space. */
export function useCreateFoodRecipe() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/recipes", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Changes a hand-written recipe of the space. */
export function useUpdateFoodRecipe() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/workspaces/{id}/food/recipes/{rid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Deletes a hand-written recipe of the space; plan entries keep the title. */
export function useDeleteFoodRecipe() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/recipes/{rid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Marks a recipe as a favourite of the space. */
export function useAddFoodFavorite() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/favorites/{rid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Removes the favourite mark of the space. */
export function useRemoveFoodFavorite() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/favorites/{rid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Adds hand-written shopping lines; one batch is «добавить недостающее». */
export function useAddFoodShoppingManual() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/manual", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** «Добавить всё для рецептов»: materializes the selected plan week's recipe needs as explicit lines. */
export function useAddFoodShoppingRecipes() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/recipes", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Sends the shopping list as an interactive Telegram widget to the caller or the family. */
export function useShareFoodShoppingWidget() {
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/widget");
}

/** Sends the live shopping message with a deep link to the app; it updates in place after changes. */
export function useShareFoodShoppingLive() {
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/live");
}

/** Empties the workspace shopping list (lines, edits and bought marks). */
export function useClearFoodShopping() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/clear", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Parses a receipt QR code into basic cooking products for «Дома». */
export function useParseFoodReceipt() {
  return $api.useMutation("post", "/workspaces/{id}/food/pantry/receipt/parse");
}

/** Adds reviewed receipt products to «Дома». */
export function useApplyFoodReceipt() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/pantry/receipt/apply", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** «Дома» rows of the space, grouped by place on the screen. */
export function useFoodPantry(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/pantry",
    { params: { path: { id: spaceId } } },
    { enabled: spaceId !== "" },
  );
}

/** Adds a «Дома» row; the client may choose the row id for offline retries. */
export function useCreateFoodPantry() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/pantry", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Changes a «Дома» row: marks, quantities, place and expiry. */
export function useUpdateFoodPantry() {
  const queryClient = useQueryClient();
  return $api.useMutation("patch", "/workspaces/{id}/food/pantry/{pid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Adds a delta to a «Дома» quantity; two «+1» give +2. */
export function useAdjustFoodPantry() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/pantry/{pid}/adjust", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Removes a «Дома» row; an already gone row is not an error. */
export function useDeleteFoodPantry() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/pantry/{pid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Undoes one assistant update of «Дома»; rows changed since are reported back. */
export function useUndoFoodPantryBatch() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/pantry/batches/{bid}/undo", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Refetches food data after a change made outside these hooks (the assistant). */
export function useRefreshFood() {
  const queryClient = useQueryClient();
  return useCallback(() => invalidateFood(queryClient), [queryClient]);
}

/** One user-managed «Купить» list of the space with computed annotations. */
export function useFoodShopping(spaceId: string, week?: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/shopping",
    {
      params: {
        path: { id: spaceId },
        ...(week ? { query: { week } } : {}),
      },
    },
    { enabled: spaceId !== "" },
  );
}

/** Removes a hand-added shopping line; the row leaves the list when it was the last part. */
export function useDeleteFoodShoppingManual() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/shopping/manual/{mid}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Adds a delta to a hand-added shopping line. */
export function useAdjustFoodShoppingManual() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/shopping/manual/{mid}/adjust", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Edits or hides a shopping row; clearing restores the row's own quantities. */
export function useSetFoodShoppingOverride() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/shopping/{key}/override", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Changes the product of a shopping row. */
export function useRenameFoodShoppingLine() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/shopping/{key}/name", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Marks a shopping row bought or takes the mark back. */
export function useSetFoodShoppingBought() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/shopping/{key}/bought", {
    // The tick shows at once; the server answer only confirms it.
    onMutate: ({ params, body }) => {
      queryClient.setQueriesData<FoodShoppingList>(
        { predicate: foodQueryPredicate("/workspaces/{id}/food/shopping", params.path.id, null, true) },
        (list) =>
          list && {
            ...list,
            lines: list.lines.map((line) => (line.product_key === params.path.key ? { ...line, bought: body.bought } : line)),
          },
      );
    },
    onSettled: () => invalidateFood(queryClient),
  });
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

/** Starts filling the week («Собрать неделю», «Собрать заново»): answers 202 with the job. */
export function useGenerateFoodPlan() {
  return $api.useMutation("post", "/workspaces/{id}/food/plan/generate", {});
}

/** One generation job; polls every 1.5 s while it is running. */
export function useFoodGenerationJob(spaceId: string, jobId: string | null) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/plan/generate/{job_id}",
    { params: { path: { id: spaceId, job_id: jobId ?? "" } } },
    {
      enabled: spaceId !== "" && jobId !== null,
      refetchInterval: (query) => (query.state.data?.status === "running" ? 1500 : false),
    },
  );
}

/** Latest generation job of a week, to resume polling after a reopen. */
export function useCurrentFoodGenerationJob(spaceId: string, week: string | null, enabled = true) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/plan/generate/current",
    { params: { path: { id: spaceId }, query: week ? { week } : {} } },
    {
      enabled: spaceId !== "" && week !== null && enabled,
      refetchInterval: (query) => (query.state.data?.status === "running" ? 1500 : false),
    },
  );
}

/** Puts a recipe into a slot or replaces the standing dish. */
export function useSetFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/plan/{day}/{slot}", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** One-tap swap of a slot to one of its ready-made alternatives. */
export function useSwapFoodPlanSlot() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/{slot}/swap", {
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

/** Leaves a portion of a dinner for the next day's lunch. */
export function usePutFoodDinnerOnLunch() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/plan/{day}/dinner/next-lunch", {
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

/** Pending agent suggestions of the space, oldest first (story F9-4). */
export function useFoodProposals(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/proposals",
    { params: { path: { id: spaceId }, query: { status: "pending" } } },
    { enabled: spaceId !== "" },
  );
}

/**
 * One proposal as it is now: its card stays on the screen after the answer and
 * must show what happened, also when another member answered.
 */
export function useFoodProposal(spaceId: string, pid: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/proposals/{pid}",
    { params: { path: { id: spaceId, pid } } },
    { enabled: spaceId !== "" && pid !== "", ...LIVE_QUERY },
  );
}

/** Puts back what an applied proposal changed; rows changed since stay. */
export function useUndoFoodProposal() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/proposals/{pid}/undo", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Applies a pending proposal; a 409 keeps it pending with the reason. */
export function useApplyFoodProposal() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/proposals/{pid}/apply", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Rejects a pending proposal without changing data; any member may reject. */
export function useRejectFoodProposal() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/proposals/{pid}/reject", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Confirms the personal part (memories, feedback) of a proposal; author only. */
export function useApplyFoodProposalPersonal() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/proposals/{pid}/apply-personal", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** Drops the personal part of a proposal without changing data; author only. */
export function useDropFoodProposalPersonal() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/proposals/{pid}/drop-personal", {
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
export type FoodOwnCreateBody = FoodOwnRecipeCreate;
export type FoodOwnUpdateBody = FoodOwnRecipeUpdate;
export type FoodShoppingBatchBody = FoodShoppingManualBatch;
export type FoodPrefsBody = FoodPrefsPatch;
export type FoodMyPrefsBody = FoodMemberPrefsPatch;
export type FoodPantryCreateBody = FoodPantryCreate;
export type FoodPantryPatchBody = FoodPantryPatch;
export type FoodPantryAdjustBody = FoodPantryAdjust;
export type FoodShoppingManualAdjustBody = FoodShoppingManualAdjust;
export type FoodShoppingOverrideBody = FoodShoppingOverridePut;
export type FoodShoppingBoughtBody = FoodShoppingBoughtPut;
export type FoodProposalApplyBody = FoodProposalApply;
export type { FoodRecipeCard, FoodRecipeList };

/** Starts a recipe-from-link import in a space. */
export function useCreateRecipeImport() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/recipe-imports", {
    onSuccess: () => invalidateFood(queryClient),
  });
}

/** One import job, polled while it runs (the import form lives elsewhere meanwhile). */
export function useRecipeImport(spaceId: string, jobId: string | null) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/recipe-imports/{jid}",
    { params: { path: { id: spaceId, jid: jobId ?? "" } } },
    {
      enabled: spaceId !== "" && jobId !== null,
      refetchInterval: (query) => {
        const state = query.state.data?.state;
        return state === undefined || state === "pending" || state === "running" ? 2000 : false;
      },
    },
  );
}

/** How often the running timers are re-read: another device may change them. */
const TIMERS_REFETCH_MS = 10_000;

/** Running and freshly rung cooking timers of the space. */
export function useFoodTimers(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/timers",
    { params: { path: { id: spaceId } } },
    { enabled: spaceId !== "", refetchInterval: TIMERS_REFETCH_MS },
  );
}

/** Refreshes the timer queries only; the rest of food data is unaffected. */
function invalidateTimers(queryClient: QueryClient): Promise<void> {
  return queryClient.invalidateQueries({
    predicate: (query) => typeof query.queryKey[1] === "string" && (query.queryKey[1] as string).includes("/food/timer"),
  });
}

export function useStartFoodTimer() {
  const queryClient = useQueryClient();
  return $api.useMutation("post", "/workspaces/{id}/food/timers", { onSuccess: () => invalidateTimers(queryClient) });
}

export function useCancelFoodTimer() {
  const queryClient = useQueryClient();
  return $api.useMutation("delete", "/workspaces/{id}/food/timers/{timer_id}", { onSuccess: () => invalidateTimers(queryClient) });
}

/** Phones and speakers Home Assistant offers, and what is picked. */
export function useFoodTimerPhone(spaceId: string) {
  return $api.useQuery(
    "get",
    "/workspaces/{id}/food/timer-phone",
    { params: { path: { id: spaceId } } },
    { enabled: spaceId !== "" },
  );
}

export function useSetFoodTimerPhone() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/timer-phone", { onSuccess: () => invalidateTimers(queryClient) });
}

export function useSetFoodTimerSpeakers() {
  const queryClient = useQueryClient();
  return $api.useMutation("put", "/workspaces/{id}/food/timer-speakers", { onSuccess: () => invalidateTimers(queryClient) });
}

export function useTestFoodTimerPhone() {
  return $api.useMutation("post", "/workspaces/{id}/food/timer-phone/test");
}
