import { useState } from "react";

import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Notice, Sheet, TextField } from "../../ui/controls";
import { useCreateRecipeImport, useRecipeImport } from "./data";

/** Progress steps of a URL import, in order (labels match the server steps). */
export const IMPORT_STEPS = [
  { step: "fetch", label: "Загрузили страницу" },
  { step: "parse", label: "Нашли рецепт" },
  { step: "photos", label: "Достали фото" },
  { step: "match", label: "Привязали ингредиенты" },
] as const;

export type ImportStepName = (typeof IMPORT_STEPS)[number]["step"];

/** Russian label of the step a failed import stopped at. */
export function importStepLabel(step: string | null | undefined): string {
  switch (step) {
    case "fetch":
      return "Загрузка страницы";
    case "parse":
      return "Разбор рецепта";
    case "photos":
      return "Загрузка фото";
    case "match":
      return "Ингредиенты";
    default:
      return "Импорт";
  }
}

/**
 * «Новый рецепт → Из ссылки»: paste a URL, watch the import steps live.
 * Closing the sheet mid-import is safe — the job keeps running on the server
 * and the recipe carries its label in «Рецепты». On success the review opens
 * the ordinary own-recipe form pre-filled; on failure the sheet offers hand
 * entry instead.
 */
export function RecipeImportForm({
  workspaceId,
  onClose,
  onReview,
  onManual,
}: {
  workspaceId: string;
  onClose: () => void;
  /** Open the check screen (own-recipe form) for the imported recipe. */
  onReview: (recipeId: string) => void;
  /** Open the blank own-recipe form (paste the recipe text by hand). */
  onManual: () => void;
}) {
  const host = useHost();
  const create = useCreateRecipeImport();
  const [url, setUrl] = useState("");
  const [jobId, setJobId] = useState<string | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const job = useRecipeImport(workspaceId, jobId);
  const state = job.data?.state;
  const activeStep = job.data?.step ?? "fetch";
  const activeIndex = IMPORT_STEPS.findIndex((s) => s.step === activeStep);

  async function submit() {
    const target = url.trim();
    if (target === "") {
      setFailed("Вставьте ссылку на страницу рецепта.");
      return;
    }
    setFailed(null);
    try {
      const started = await create.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { url: target },
      });
      host.haptic("success");
      setJobId(started.id);
    } catch (cause) {
      host.haptic("error");
      setFailed(describeApiError(cause));
    }
  }

  return (
    <Sheet title="Новый рецепт по ссылке" onClose={onClose}>
      <div className="cv-form">
        {failed !== null && (
          <Notice tone="error">
            <span>{failed}</span>
          </Notice>
        )}
        <TextField
          id="recipe-import-url"
          label="Ссылка на рецепт"
          placeholder="https://example.ru/recipe/…"
          inputMode="url"
          value={url}
          onChange={(event) => setUrl(event.target.value)}
          disabled={state === "pending" || state === "running"}
        />
        {jobId === null ? (
          <Button variant="primary" block loading={create.isPending} onClick={() => void submit()}>
            Загрузить рецепт
          </Button>
        ) : (
          <>
            <ol className="food-import__steps" aria-label="Ход импорта">
              {IMPORT_STEPS.map((s, index) => {
                const done = state === "awaiting_review" || state === "done" || index < activeIndex;
                const current = (state === "pending" || state === "running") && index === activeIndex;
                const broken = state === "failed" && index === activeIndex;
                return (
                  <li key={s.step} className={done ? "is-done" : current ? "is-current" : broken ? "is-failed" : ""}>
                    {done ? "✓ " : current ? "… " : broken ? "! " : ""}
                    {s.label}
                  </li>
                );
              })}
            </ol>
            {state === "failed" && (
              <Notice tone="error">
                <span>
                  Не удалось ({importStepLabel(job.data?.step)}). {job.data?.error || "Вставьте текст рецепта вручную."}
                </span>
              </Notice>
            )}
            {state === "awaiting_review" && job.data?.recipe_id && (
              <Button variant="primary" block onClick={() => onReview(job.data.recipe_id as string)}>
                Проверить рецепт
              </Button>
            )}
            {state === "failed" && (
              <>
                <Button
                  variant="primary"
                  block
                  onClick={() => {
                    setJobId(null);
                    setFailed(null);
                    document.getElementById("recipe-import-url")?.focus();
                  }}
                >
                  Попробовать ещё раз
                </Button>
                <Button block onClick={onManual}>
                  Вставить текст вручную
                </Button>
              </>
            )}
            {(state === "pending" || state === "running" || state === undefined) && (
              <p className="cv-field__hint">Можно закрыть окно и вернуться позже — рецепт уже в списке «Рецепты».</p>
            )}
          </>
        )}
      </div>
    </Sheet>
  );
}
