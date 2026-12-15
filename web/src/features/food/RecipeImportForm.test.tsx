import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithHost } from "../../test/render";
import { useRecipeImport } from "./data";
import { importStatusLabel } from "./catalog";
import { RecipeImportForm } from "./RecipeImportForm";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useCreateRecipeImport: vi.fn(() => ({
      mutateAsync: vi.fn().mockResolvedValue({ id: "job-1", state: "pending", step: "fetch" }),
      isPending: false,
    })),
    useRecipeImport: vi.fn(() => ({ data: undefined })),
  };
});

const jobMock = vi.mocked(useRecipeImport);

function jobQuery(data: unknown) {
  return {
    data,
    isPending: false,
    isError: false,
    isSuccess: true,
    isFetching: false,
    error: null,
    refetch: vi.fn(),
  };
}

describe("RecipeImportForm", () => {
  beforeEach(() => {
    jobMock.mockImplementation(() => jobQuery(undefined) as never);
  });

  it("shows the live steps while the import runs", async () => {
    jobMock.mockImplementation(() =>
      jobQuery({ id: "job-1", state: "running", step: "photos", error: "", recipe_id: "r1" }) as never,
    );
    const onReview = vi.fn();
    renderWithHost(
      <RecipeImportForm workspaceId="ws1" onClose={() => {}} onReview={onReview} onManual={() => {}} />,
    );
    // Start the import (the mocked job appears after submit).
    fireEvent.change(screen.getByLabelText(/Ссылка на рецепт/), {
      target: { value: "https://example.ru/recipe" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Загрузить рецепт" }));
    expect(await screen.findByText(/Загрузили страницу/)).toBeTruthy();
    expect(screen.getByText(/Нашли рецепт/)).toBeTruthy();
    expect(screen.getByText(/Достали фото/)).toBeTruthy();
    expect(screen.getByText(/Привязали ингредиенты/)).toBeTruthy();
    expect(screen.getByText(/можно закрыть окно/i)).toBeTruthy();
  });

  it("offers the review when the import awaits it", async () => {
    const onReview = vi.fn();
    jobMock.mockImplementation(() =>
      jobQuery({
        id: "job-1",
        state: "awaiting_review",
        step: "review",
        error: "",
        recipe_id: "recipe-7",
      }) as never,
    );
    renderWithHost(
      <RecipeImportForm workspaceId="ws1" onClose={() => {}} onReview={onReview} onManual={() => {}} />,
    );
    fireEvent.change(screen.getByLabelText(/Ссылка на рецепт/), {
      target: { value: "https://example.ru/recipe" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Загрузить рецепт" }));
    fireEvent.click(await screen.findByRole("button", { name: "Проверить рецепт" }));
    expect(onReview).toHaveBeenCalledWith("recipe-7");
  });

  it("shows the failed step and the manual fallback", async () => {
    const onManual = vi.fn();
    jobMock.mockImplementation(() =>
      jobQuery({
        id: "job-1",
        state: "failed",
        step: "fetch",
        error: "Не удалось открыть сайт.",
        recipe_id: "r1",
      }) as never,
    );
    renderWithHost(
      <RecipeImportForm workspaceId="ws1" onClose={() => {}} onReview={() => {}} onManual={onManual} />,
    );
    fireEvent.change(screen.getByLabelText(/Ссылка на рецепт/), {
      target: { value: "https://closed.example/r" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Загрузить рецепт" }));
    expect(await screen.findByText(/Не удалось \(Загрузка страницы\)/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Попробовать ещё раз" }));
    expect(await screen.findByRole("button", { name: "Загрузить рецепт" })).toBeInTheDocument();
    expect(document.activeElement).toBe(screen.getByLabelText(/Ссылка на рецепт/));

    // A fresh attempt fails again, and the manual fallback still works.
    fireEvent.click(screen.getByRole("button", { name: "Загрузить рецепт" }));
    fireEvent.click(await screen.findByRole("button", { name: "Вставить текст вручную" }));
    expect(onManual).toHaveBeenCalled();
  });
});

describe("importStatusLabel", () => {
  it("names every state", () => {
    expect(importStatusLabel("running")).toBe("Импорт…");
    expect(importStatusLabel("awaiting_review")).toBe("Ждёт проверки");
    expect(importStatusLabel("failed", "parse")).toBe("Не удалось: Разбор рецепта");
    expect(importStatusLabel(null)).toBeNull();
    expect(importStatusLabel(undefined)).toBeNull();
  });
});
