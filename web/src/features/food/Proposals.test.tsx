import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../host/HostContext";
import { makeFakeHost } from "../../test/fakeHost";
import type { FoodProposal } from "../../api/client";
import { ProposalCard, ProposalsSection } from "./Proposals";
import {
  useApplyFoodProposal,
  useApplyFoodProposalPersonal,
  useDropFoodProposalPersonal,
  useFoodProposals,
  useRejectFoodProposal,
} from "./data";

const hoisted = vi.hoisted(() => ({
  currentUser: { id: "user-1" } as { id: string } | null,
  getTitle: vi.fn(async (_path: string, init: { params: { path: { rid: string } } }) => ({
    data: { title: `Блюдо ${init.params.path.rid}` },
    error: null,
  })),
}));

vi.mock("../../auth/AuthProvider", () => ({
  useOptionalUser: () => hoisted.currentUser,
}));

vi.mock("../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/client")>();
  return { ...actual, api: { GET: hoisted.getTitle } };
});

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  const query = (data: unknown) => ({
    data,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
  });
  const mutation = () => ({ mutateAsync: vi.fn().mockResolvedValue({}), isPending: false });
  return {
    ...actual,
    useFoodProposals: vi.fn(() => query(null)),
    useApplyFoodProposal: vi.fn(mutation),
    useRejectFoodProposal: vi.fn(mutation),
    useApplyFoodProposalPersonal: vi.fn(mutation),
    useDropFoodProposalPersonal: vi.fn(mutation),
  };
});

const proposalsMock = vi.mocked(useFoodProposals);
const applyMock = vi.mocked(useApplyFoodProposal);
const rejectMock = vi.mocked(useRejectFoodProposal);
const applyPersonalMock = vi.mocked(useApplyFoodProposalPersonal);
const dropPersonalMock = vi.mocked(useDropFoodProposalPersonal);

function makeProposal(partial: Partial<FoodProposal> = {}): FoodProposal {
  return {
    id: "p-1",
    workspace_id: "space-1",
    author_id: "user-1",
    author_name: "Аня",
    source: "voice",
    screen: "week",
    transcript: "замени пятницу на что-то быстрое",
    explanation: "Заменю ужин пятницы на плов.",
    ops: [
      { op: "plan.set", day: "2026-12-18", slot: "dinner", recipe_id: "recipe-2", expect_recipe_id: "recipe-1", servings: 4 },
      { op: "shop.hide", product_key: "name:соль" },
    ],
    memories: [
      { text: "плов нравится", tags: [] },
      { text: "жирное не предлагать", tags: ["fatty"] },
    ],
    status: "pending",
    personal_status: "none",
    error: { code: "", op_index: null, reason: "" },
    created_at: "2026-12-14T10:00:00Z",
    apply_until: "2026-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
    ...partial,
  };
}

function pendingQuery(items: FoodProposal[]) {
  return {
    data: { items },
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
  } as unknown as ReturnType<typeof useFoodProposals>;
}

function renderWithProviders(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const host = makeFakeHost();
  return {
    host,
    client,
    ...render(
      <QueryClientProvider client={client}>
        <HostContext.Provider value={host}>{ui}</HostContext.Provider>
      </QueryClientProvider>,
    ),
  };
}

beforeEach(() => {
  hoisted.currentUser = { id: "user-1" };
});

describe("ProposalCard", () => {
  it("shows «было → стало» lines, transcript and memories for the author", async () => {
    proposalsMock.mockReturnValue(pendingQuery([makeProposal()]));
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    expect(await screen.findByText("План, 18 дек. Ужин: Блюдо recipe-1 → Блюдо recipe-2, 4 порции")).toBeInTheDocument();
    expect(screen.getByText("Купить: убрать соль из списка")).toBeInTheDocument();
    // The transcript is collapsed by default and unfolds on demand.
    const transcript = screen.getByText("Расшифровка").closest("details");
    expect(transcript).not.toBeNull();
    expect((transcript as HTMLDetailsElement).open).toBe(false);
    fireEvent.click(screen.getByText("Расшифровка"));
    expect((transcript as HTMLDetailsElement).open).toBe(true);
    expect(screen.getByText("замени пятницу на что-то быстрое")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Запомнить: плов нравится" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Запомнить: жирное не предлагать" })).toBeChecked();
  });

  it("keeps recipe titles out of the recipe card query cache", async () => {
    proposalsMock.mockReturnValue(pendingQuery([makeProposal()]));
    const { client } = renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    await screen.findByText("План, 18 дек. Ужин: Блюдо recipe-1 → Блюдо recipe-2, 4 порции");
    // A title string under the generated ["get", path, …] key would be read as a full card and crash the recipe view.
    const keys = client.getQueryCache().getAll().map((q) => q.queryKey);
    expect(keys.some((key) => key[0] === "get")).toBe(false);
  });

  it("sends unchecked memories as skip_memories on apply", async () => {
    const apply = vi.fn().mockResolvedValue({});
    applyMock.mockReturnValue({ mutateAsync: apply, isPending: false } as unknown as ReturnType<typeof useApplyFoodProposal>);
    const resolved = vi.fn();
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" onResolved={resolved} />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Запомнить: жирное не предлагать" }));
    fireEvent.click(screen.getByRole("button", { name: "Применить" }));
    await waitFor(() => expect(apply).toHaveBeenCalledWith({
      params: { path: { id: "space-1", pid: "p-1" } },
      body: { skip_memories: [1] },
    }));
    expect(resolved).toHaveBeenCalled();
  });

  it("shows conflict codes as Russian text and keeps the proposal pending", async () => {
    const apply = vi.fn().mockRejectedValue({ code: "plan_changed", message: "changed" });
    applyMock.mockReturnValue({ mutateAsync: apply, isPending: false } as unknown as ReturnType<typeof useApplyFoodProposal>);
    const resolved = vi.fn();
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" onResolved={resolved} />);
    fireEvent.click(await screen.findByRole("button", { name: "Применить" }));
    expect(await screen.findByText("План изменился, пока предложение ждало. Обновите неделю и попросите ещё раз.")).toBeInTheDocument();
    expect(resolved).not.toHaveBeenCalled();
  });

  it("rejects with a confirm and reports unsafe recipes", async () => {
    const reject = vi.fn().mockRejectedValue({ code: "unsafe_recipe", message: "allergy" });
    rejectMock.mockReturnValue({ mutateAsync: reject, isPending: false } as unknown as ReturnType<typeof useRejectFoodProposal>);
    const { host } = renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-2" />);
    fireEvent.click(await screen.findByRole("button", { name: "Отклонить" }));
    await waitFor(() => expect(host.showConfirm).toHaveBeenCalled());
    expect(await screen.findByText("Блюдо не подходит кому-то из участников (аллергия).")).toBeInTheDocument();
  });

  it("hides transcript and memories from other members", async () => {
    const redacted = makeProposal({ transcript: null, memories: [] });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={redacted} currentUserId="user-2" />);
    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByText(/замени пятницу/)).not.toBeInTheDocument();
  });

  it("asks the author to confirm notes separately and drops them on request", async () => {
    const personal = makeProposal({ status: "applied", personal_status: "pending" });
    const drop = vi.fn().mockResolvedValue({});
    dropPersonalMock.mockReturnValue({ mutateAsync: drop, isPending: false } as unknown as ReturnType<typeof useDropFoodProposalPersonal>);
    const applyPersonal = vi.fn().mockResolvedValue({});
    applyPersonalMock.mockReturnValue({
      mutateAsync: applyPersonal,
      isPending: false,
    } as unknown as ReturnType<typeof useApplyFoodProposalPersonal>);
    const resolved = vi.fn();
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={personal} currentUserId="user-1" onResolved={resolved} />);
    expect(await screen.findByText("Подтвердите заметки")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Подтвердить заметки" }));
    await waitFor(() => expect(applyPersonal).toHaveBeenCalledWith({
      params: { path: { id: "space-1", pid: "p-1" } },
      body: { skip_memories: [] },
    }));
    expect(resolved).toHaveBeenCalled();
    resolved.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Не запоминать" }));
    await waitFor(() => expect(drop).toHaveBeenCalled());
    expect(resolved).toHaveBeenCalled();
  });

  it("shows no personal block to other members", async () => {
    const personal = makeProposal({ status: "applied", personal_status: "pending" });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={personal} currentUserId="user-2" />);
    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    expect(screen.queryByText("Подтвердите заметки")).not.toBeInTheDocument();
  });

  it("marks the failed op of the last apply", async () => {
    const failed = makeProposal({ error: { code: "shop_changed", op_index: 1, reason: "строка ушла" } });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={failed} currentUserId="user-1" />);
    expect(await screen.findByText("Список «Купить» изменился. Обновите его и попросите ещё раз. строка ушла")).toBeInTheDocument();
    expect(screen.getByText("— здесь ошибка")).toBeInTheDocument();
  });
});

describe("ProposalsSection", () => {
  it("shows the list even when voice is off", async () => {
    hoisted.currentUser = { id: "user-1" };
    proposalsMock.mockReturnValue(pendingQuery([makeProposal()]));
    renderWithProviders(<ProposalsSection workspaceId="space-1" />);
    expect(await screen.findByText("Предложения (1)")).toBeInTheDocument();
    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
  });

  it("renders nothing without proposals and retries on error", async () => {
    proposalsMock.mockReturnValue(pendingQuery([]));
    const { unmount } = renderWithProviders(<ProposalsSection workspaceId="space-1" />);
    await waitFor(() => expect(screen.queryByText(/Предложения/)).not.toBeInTheDocument());
    unmount();
    const refetch = vi.fn();
    proposalsMock.mockReturnValue({
      data: undefined,
      isPending: false,
      isError: true,
      isSuccess: false,
      error: new Error("down"),
      refetch,
    } as unknown as ReturnType<typeof useFoodProposals>);
    renderWithProviders(<ProposalsSection workspaceId="space-1" />);
    expect(await screen.findByText(/Не удалось загрузить предложения/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Повторить" }));
    expect(refetch).toHaveBeenCalled();
  });
});
