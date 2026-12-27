import createClient from "openapi-fetch";

import { createAuthMiddleware } from "./authMiddleware";
import type { components, paths } from "./schema";

/** Payload types generated from `api/openapi.yaml`. */
export type Me = components["schemas"]["Me"];
export type DeliveryMode = components["schemas"]["DeliveryMode"];
export type Reminder = components["schemas"]["Reminder"];
export type ReminderOccurrence = components["schemas"]["ReminderOccurrence"];
export type CreateReminderRequest = components["schemas"]["CreateReminderRequest"];
export type UpdateReminderRequest = components["schemas"]["UpdateReminderRequest"];
export type TelegramAuthResponse = components["schemas"]["TelegramAuthResponse"];
export type APIToken = components["schemas"]["APIToken"];
export type Connection = components["schemas"]["Connection"];
export type APITokenScope = components["schemas"]["APITokenScope"];
export type CreateTokenRequest = components["schemas"]["CreateTokenRequest"];
export type CreatedToken = components["schemas"]["CreatedToken"];
export type Workspace = components["schemas"]["Workspace"];
export type WorkspaceMember = components["schemas"]["WorkspaceMember"];
export type TodoList = components["schemas"]["TodoList"];
export type TodoItem = components["schemas"]["TodoItem"];
export type Module = components["schemas"]["Module"];
export type UpdateMeRequest = components["schemas"]["UpdateMeRequest"];
export type HealthReading = components["schemas"]["HealthReading"];
export type HealthReadingInput = components["schemas"]["HealthReadingInput"];
export type HealthDiary = components["schemas"]["HealthDiary"];
export type HealthKind = components["schemas"]["HealthKind"];
export type HealthMetric = components["schemas"]["HealthMetric"];
export type HealthBucket = components["schemas"]["HealthBucket"];
export type HealthSeries = components["schemas"]["HealthSeries"];
export type HealthPoint = components["schemas"]["HealthPoint"];
export type HealthSummary = components["schemas"]["HealthSummary"];
export type HealthProfile = components["schemas"]["HealthProfile"];
export type WorkspaceCandidate = components["schemas"]["WorkspaceCandidate"];
export type CreateWorkspaceRequest = components["schemas"]["CreateWorkspaceRequest"];
export type RenameWorkspaceRequest = components["schemas"]["RenameWorkspaceRequest"];
export type AddWorkspaceMemberRequest = components["schemas"]["AddWorkspaceMemberRequest"];
export type CraftCategory = components["schemas"]["CraftCategory"];
export type CraftManufacturer = components["schemas"]["CraftManufacturer"];
export type CraftUnit = components["schemas"]["CraftUnit"];
export type CraftField = components["schemas"]["CraftField"];
export type CraftReference = components["schemas"]["CraftReference"];
export type CraftItem = components["schemas"]["CraftItem"];
export type CraftItemInput = components["schemas"]["CraftItemInput"];
export type CraftStockEntry = components["schemas"]["CraftStockEntry"];
export type SetCraftStockRequest = components["schemas"]["SetCraftStockRequest"];
export type AdjustCraftStockRequest = components["schemas"]["AdjustCraftStockRequest"];
export type UpdateCraftStockMetaRequest = components["schemas"]["UpdateCraftStockMetaRequest"];
export type LinkCraftItemRequest = components["schemas"]["LinkCraftItemRequest"];
export type Wish = components["schemas"]["Wish"];
export type WishLink = components["schemas"]["WishLink"];
export type WishStatus = components["schemas"]["WishStatus"];
export type WishInput = components["schemas"]["WishInput"];
export type WishUpdateRequest = components["schemas"]["WishUpdateRequest"];
export type WishLinkInput = components["schemas"]["WishLinkInput"];
export type MarkWishBoughtRequest = components["schemas"]["MarkWishBoughtRequest"];
export type Project = components["schemas"]["Project"];
export type ProjectMaterial = components["schemas"]["ProjectMaterial"];
export type ProjectInput = components["schemas"]["ProjectInput"];
export type SetProjectMaterialRequest = components["schemas"]["SetProjectMaterialRequest"];
export type UseProjectMaterialRequest = components["schemas"]["UseProjectMaterialRequest"];
export type FoodMeal = components["schemas"]["FoodMeal"];
export type FoodPlannedMeal = components["schemas"]["FoodPlannedMeal"];
export type FoodPrefs = components["schemas"]["FoodPrefs"];
export type FoodPrefsPatch = components["schemas"]["FoodPrefsPatch"];
export type FoodMeals = components["schemas"]["FoodMeals"];
export type FoodMealsPatch = components["schemas"]["FoodMealsPatch"];
export type FoodMemberDiet = components["schemas"]["FoodMemberDiet"];
export type FoodMemberPrefs = components["schemas"]["FoodMemberPrefs"];
export type FoodMemberPrefsPatch = components["schemas"]["FoodMemberPrefsPatch"];
export type FoodIngredientRef = components["schemas"]["FoodIngredientRef"];
export type FoodIngredientSuggestion = components["schemas"]["FoodIngredientSuggestion"];
export type FoodShoppingShareRequest = components["schemas"]["FoodShoppingShareRequest"];
export type FoodShoppingShareResult = components["schemas"]["FoodShoppingShareResult"];
export type FoodNote = components["schemas"]["FoodNote"];
export type FoodNotify = components["schemas"]["FoodNotify"];
export type FoodNotifyPatch = components["schemas"]["FoodNotifyPatch"];
export type FoodPlan = components["schemas"]["FoodPlan"];
export type FoodPlanEntry = components["schemas"]["FoodPlanEntry"];
export type FoodPlanSummary = components["schemas"]["FoodPlanSummary"];
export type FoodPlanSet = components["schemas"]["FoodPlanSet"];
export type FoodSlotMark = components["schemas"]["FoodSlotMark"];
export type FoodPlanMove = components["schemas"]["FoodPlanMove"];
export type FoodPlanGenerate = components["schemas"]["FoodPlanGenerate"];
export type FoodPlanGeneration = components["schemas"]["FoodPlanGeneration"];
export type FoodGenerationJob = components["schemas"]["FoodGenerationJob"];
export type FoodPlanAlternative = components["schemas"]["FoodPlanAlternative"];
export type FoodPlanAlternatives = components["schemas"]["FoodPlanAlternatives"];
export type FoodWriteoffAction = components["schemas"]["FoodWriteoffAction"];
export type FoodWriteoffLine = components["schemas"]["FoodWriteoffLine"];
export type FoodPlanCooked = components["schemas"]["FoodPlanCooked"];
export type FoodWriteoffProposal = components["schemas"]["FoodWriteoffProposal"];
export type FoodWriteoffPreview = components["schemas"]["FoodWriteoffPreview"];
export type FoodPlanComment = components["schemas"]["FoodPlanComment"];
export type FoodPlanCommentCreate = components["schemas"]["FoodPlanCommentCreate"];
export type FoodFeedbackPut = components["schemas"]["FoodFeedbackPut"];
export type FoodRecipeSummary = components["schemas"]["FoodRecipeSummary"];
export type FoodRecipeList = components["schemas"]["FoodRecipeList"];
export type FoodRecipeCard = components["schemas"]["FoodRecipeCard"];
export type FoodRecipeIngredient = components["schemas"]["FoodRecipeIngredient"];
export type FoodRecipeStep = components["schemas"]["FoodRecipeStep"];
export type FoodRecipeVariant = components["schemas"]["FoodRecipeVariant"];
export type FoodRecipeMemberFeedback = components["schemas"]["FoodRecipeMemberFeedback"];
export type FoodMyFeedback = components["schemas"]["FoodMyFeedback"];
export type FoodOwnRecipeCreate = components["schemas"]["FoodOwnRecipeCreate"];
export type FoodOwnRecipeUpdate = components["schemas"]["FoodOwnRecipeUpdate"];
export type FoodShoppingManualCreate = components["schemas"]["FoodShoppingManualCreate"];
export type FoodShoppingManualBatch = components["schemas"]["FoodShoppingManualBatch"];
export type FoodPantryItem = components["schemas"]["FoodPantryItem"];
export type FoodPantryList = components["schemas"]["FoodPantryList"];
export type FoodPlanCommentList = components["schemas"]["FoodPlanCommentList"];
export type FoodPantryCreate = components["schemas"]["FoodPantryCreate"];
export type FoodPantryPatch = components["schemas"]["FoodPantryPatch"];
export type FoodPantryAdjust = components["schemas"]["FoodPantryAdjust"];
export type FoodShoppingLine = components["schemas"]["FoodShoppingLine"];
export type FoodReceiptItem = components["schemas"]["FoodReceiptItem"];
export type FoodReceiptParse = components["schemas"]["FoodReceiptParse"];
export type FoodShoppingList = components["schemas"]["FoodShoppingList"];
export type FoodShoppingManualAdjust = components["schemas"]["FoodShoppingManualAdjust"];
export type FoodShoppingOverridePut = components["schemas"]["FoodShoppingOverridePut"];
export type FoodShoppingBoughtPut = components["schemas"]["FoodShoppingBoughtPut"];
export type FoodConflict = components["schemas"]["ConflictError"];
export type FoodProposal = components["schemas"]["FoodProposal"];
export type FoodProposalList = components["schemas"]["FoodProposalList"];
export type FoodProposalOp = components["schemas"]["FoodProposalOp"];
export type FoodProposalMemory = components["schemas"]["FoodProposalMemory"];
export type FoodProposalApply = components["schemas"]["FoodProposalApply"];
export type ApiError = components["schemas"]["Error"];

/** Fetch implementation accepted by the client factory (injectable in tests). */
export type FetchLike = (request: Request) => Promise<Response>;

/**
 * Builds a typed API client.
 *
 * URLs are relative to the page origin: the Go binary serves the WebApp and the
 * API together, and the Vite dev server proxies `/api` to the backend.
 */
export function createApiClient(fetchImpl: FetchLike = (request) => globalThis.fetch(request), baseUrl = "/api/v1") {
  const client = createClient<paths>({ baseUrl, fetch: fetchImpl });
  client.use(createAuthMiddleware(fetchImpl));
  return client;
}

/** Typed client for the Cublyverse HTTP API. */
export const api = createApiClient();
