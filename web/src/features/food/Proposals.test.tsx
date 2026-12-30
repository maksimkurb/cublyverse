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
  useFoodProposal,
  useFoodProposals,
  useRejectFoodProposal,
  useUndoFoodProposal,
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
    useUndoFoodProposal: vi.fn(mutation),
    useFoodProposal: vi.fn(() => query(undefined)),
  };
});

const proposalsMock = vi.mocked(useFoodProposals);
const applyMock = vi.mocked(useApplyFoodProposal);
const rejectMock = vi.mocked(useRejectFoodProposal);
const applyPersonalMock = vi.mocked(useApplyFoodProposalPersonal);
const dropPersonalMock = vi.mocked(useDropFoodProposalPersonal);
const undoMock = vi.mocked(useUndoFoodProposal);
const oneMock = vi.mocked(useFoodProposal);

/** What GET of the one proposal answers. */
function serverSays(proposal: FoodProposal | undefined) {
  oneMock.mockReturnValue({ data: proposal, refetch: vi.fn() } as unknown as ReturnType<typeof useFoodProposal>);
}

function mutationMock<T>(mutateAsync: unknown): T {
  return { mutateAsync, isPending: false } as unknown as T;
}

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
    apply_until: "2099-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
    can_undo: false,
    undo_restored: 0,
    undo_skipped: [],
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
  serverSays(undefined);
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

  it("asks, applies without the unchecked memories and then says what was done", async () => {
    const done = makeProposal({ status: "applied", can_undo: true, updated_at: "2026-12-14T11:00:00Z" });
    const apply = vi.fn().mockResolvedValue(done);
    applyMock.mockReturnValue(mutationMock(apply));
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    const card = screen.getByRole("region", { name: "Применить изменения?" });
    expect(card.getAttribute("data-state")).toBe("ask");
    expect(screen.getByText("4 изменения · Аня · голосом")).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("checkbox", { name: "Запомнить: жирное не предлагать" }));
    fireEvent.click(screen.getByRole("button", { name: "Применить" }));
    await waitFor(() => expect(apply).toHaveBeenCalledWith({
      params: { path: { id: "space-1", pid: "p-1" } },
      body: { skip_memories: [1] },
    }));
    // The card stays, now as a result with «Вернуть».
    expect(await screen.findByRole("region", { name: "Изменения применены" })).toBe(card);
    expect(card.getAttribute("data-state")).toBe("done");
    expect(screen.getByRole("button", { name: "Вернуть" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Не надо" })).not.toBeInTheDocument();
  });

  it("keeps the question after a failure and says nothing changed", async () => {
    const apply = vi.fn().mockRejectedValue({ code: "plan_changed", message: "changed" });
    applyMock.mockReturnValue(mutationMock(apply));
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    fireEvent.click(await screen.findByRole("button", { name: "Применить" }));
    expect(
      await screen.findByText(
        "Ничего не изменилось. План изменился, пока предложение ждало. Обновите неделю и попросите ещё раз.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Применить изменения?" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Применить" })).toBeEnabled();
  });

  it("refuses without a confirm dialog and keeps the card", async () => {
    const add = makeProposal({ ops: [{ op: "shop.add", week: "2026-12-14", name: "Молоко" }], memories: [] });
    const reject = vi.fn().mockResolvedValue({ ...add, status: "rejected", updated_at: "2026-12-14T11:00:00Z" });
    rejectMock.mockReturnValue(mutationMock(reject));
    const { host } = renderWithProviders(<ProposalCard spaceId="space-1" proposal={add} currentUserId="user-1" />);
    fireEvent.click(screen.getByRole("button", { name: "Не надо" }));
    expect(await screen.findByRole("region", { name: "Не добавлено" })).toBeInTheDocument();
    expect(screen.getByText("Ничего не изменилось")).toBeInTheDocument();
    expect(host.showConfirm).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: /Добавить|Вернуть|Не надо/ })).not.toBeInTheDocument();
  });

  it("takes the state from the server after a reopen or another member's answer", async () => {
    const stale = makeProposal({ ops: [{ op: "shop.add", week: "2026-12-14", name: "Молоко" }], memories: [] });
    serverSays({ ...stale, status: "applied", can_undo: true, updated_at: "2026-12-14T11:00:00Z" });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={stale} currentUserId="user-2" />);
    expect(screen.getByRole("region", { name: "Добавлено в покупки" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Вернуть" })).toBeInTheDocument();
  });

  it("has no «Вернуть» when there is nothing to put back", () => {
    renderWithProviders(
      <ProposalCard spaceId="space-1" proposal={makeProposal({ status: "applied" })} currentUserId="user-1" />,
    );
    expect(screen.getByRole("region", { name: "Изменения применены" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Вернуть" })).not.toBeInTheDocument();
  });

  it("says an expired proposal changed nothing", () => {
    renderWithProviders(
      <ProposalCard spaceId="space-1" proposal={makeProposal({ status: "expired" })} currentUserId="user-1" />,
    );
    expect(screen.getByRole("region", { name: "Предложение устарело" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Применить|Не надо/ })).not.toBeInTheDocument();
  });

  it("undoes and names what was left alone", async () => {
    const applied = makeProposal({ status: "applied", can_undo: true });
    const undo = vi.fn().mockResolvedValue({
      ...applied,
      status: "undone",
      can_undo: false,
      undo_restored: 1,
      undo_skipped: ["соль"],
      updated_at: "2026-12-14T12:00:00Z",
    });
    undoMock.mockReturnValue(mutationMock(undo));
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={applied} currentUserId="user-1" />);
    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(undo).toHaveBeenCalledWith({ params: { path: { id: "space-1", pid: "p-1" } } }));
    expect(await screen.findByRole("region", { name: "Возвращено не всё" })).toBeInTheDocument();
    expect(screen.getByText("Эту строку уже меняли после: соль")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Вернуть" })).not.toBeInTheDocument();
  });

  it("hides transcript and memories from other members", async () => {
    const redacted = makeProposal({ transcript: null, memories: [] });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={redacted} currentUserId="user-2" />);
    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByText(/замени пятницу/)).not.toBeInTheDocument();
  });

  it("asks the author about their notes after another member applied the rest", async () => {
    const personal = makeProposal({ status: "applied", personal_status: "pending" });
    const drop = vi.fn().mockResolvedValue({});
    dropPersonalMock.mockReturnValue(mutationMock(drop));
    const applyPersonal = vi.fn().mockResolvedValue({});
    applyPersonalMock.mockReturnValue(mutationMock(applyPersonal));
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={personal} currentUserId="user-1" />);
    expect(screen.getByRole("region", { name: "Запомнить?" })).toBeInTheDocument();
    expect(screen.getByText("Остальное уже применено")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Запомнить" }));
    await waitFor(() => expect(applyPersonal).toHaveBeenCalledWith({
      params: { path: { id: "space-1", pid: "p-1" } },
      body: { skip_memories: [] },
    }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Не надо" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Не надо" }));
    await waitFor(() => expect(drop).toHaveBeenCalled());
  });

  it("asks other members nothing about the author's notes", async () => {
    const personal = makeProposal({ status: "applied", personal_status: "pending" });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={personal} currentUserId="user-2" />);
    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Запомнить|Применить/ })).not.toBeInTheDocument();
  });

  it("marks the failed op of the last apply", async () => {
    const failed = makeProposal({ error: { code: "shop_changed", op_index: 1, reason: "строка ушла" } });
    renderWithProviders(<ProposalCard spaceId="space-1" proposal={failed} currentUserId="user-1" />);
    expect(await screen.findByText("Ничего не изменилось. Список «Купить» изменился. Обновите его и попросите ещё раз. строка ушла")).toBeInTheDocument();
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

  it("keeps an answered card in the list", async () => {
    proposalsMock.mockReturnValue(pendingQuery([makeProposal()]));
    const client = new QueryClient();
    const ui = () => (
      <QueryClientProvider client={client}>
        <HostContext.Provider value={makeFakeHost()}>
          <ProposalsSection workspaceId="space-1" />
        </HostContext.Provider>
      </QueryClientProvider>
    );
    const view = render(ui());
    serverSays(makeProposal({ status: "applied", updated_at: "2026-12-14T11:00:00Z" }));
    proposalsMock.mockReturnValue(pendingQuery([]));
    view.rerender(ui());
    expect(screen.getByRole("region", { name: "Изменения применены" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Предложения" })).toBeInTheDocument();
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
