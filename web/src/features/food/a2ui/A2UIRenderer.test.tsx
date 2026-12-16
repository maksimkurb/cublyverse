import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../../host/HostContext";
import { makeFakeHost } from "../../../test/fakeHost";
import type { FoodProposal } from "../../../api/client";

const { getMock, applyMock, rejectMock, A2UIRendererCoreMock } = vi.hoisted(() => ({
  getMock: vi.fn(async () => ({ data: null as unknown, error: null as unknown })),
  applyMock: vi.fn().mockResolvedValue({}),
  rejectMock: vi.fn().mockResolvedValue({}),
  A2UIRendererCoreMock: vi.fn(),
}));

vi.mock("../../../host/AuthProvider", () => ({
  useOptionalUser: () => ({ id: "user-1" } as { id: string } | null),
}));

vi.mock("../../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../../api/client")>();
  return { ...actual, api: { GET: getMock } };
});

vi.mock("../data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../data")>();
  return {
    ...actual,
    useApplyFoodProposal: vi.fn(() => ({ mutateAsync: applyMock, isPending: false })),
    useRejectFoodProposal: vi.fn(() => ({ mutateAsync: rejectMock, isPending: false })),
  };
});

vi.mock("./A2UIRendererCore", () => ({
  A2UIRendererCore: (props: { surface: unknown; onAction: (name: string, ctx: Record<string, unknown>) => void }) => {
    A2UIRendererCoreMock(props);
    return (
      <div data-testid="a2ui-core">
        A2UI surface
        <button
          data-testid="a2ui-action"
          onClick={() => void props.onAction("food.accept", { proposal_id: "p-1", action: "accept" })}
        >
          Принять
        </button>
      </div>
    );
  },
}));

vi.mock("../Proposals", () => ({
  ProposalCard: ({ proposal }: { proposal: FoodProposal }) => (
    <div data-testid="typed-proposal-card">{proposal.explanation}</div>
  ),
}));

import { A2UIRenderer } from "./A2UIRenderer";

function renderWithHost(ui: ReactElement) {
  const host = makeFakeHost();
  return {
    host,
    ...render(<HostContext.Provider value={host}>{ui}</HostContext.Provider>),
  };
}

function makeProposal(partial: Partial<FoodProposal> = {}): FoodProposal {
  return {
    id: "p-1",
    workspace_id: "space-1",
    author_id: "user-1",
    author_name: "Аня",
    source: "voice",
    screen: "week",
    transcript: null,
    explanation: "Заменю ужин пятницы на плов.",
    ops: [],
    memories: [],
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

describe("A2UIRenderer", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getMock.mockResolvedValue({
      data: {
        version: "1.0",
        createSurface: {
          surfaceId: "food-proposal-p-1",
          catalogId: "https://cublyverse.maksimkurb.dev/catalog/food/v1",
          components: [
            { component: "A2uiCard", id: "card-1", child: "col-1" },
            { component: "A2uiColumn", id: "col-1", children: ["txt-1", "btn-1"], justify: "start", align: "start" },
            { component: "A2uiText", id: "txt-1", text: "Предлагаю ужин.", variant: "body" },
            {
              component: "A2uiButton",
              id: "btn-1",
              child: "lbl-1",
              variant: "primary",
              action: [{ event: { name: "food.accept", context: { proposal_id: "p-1", action: "accept" }, userMessage: "Принять" } }],
            },
            { component: "A2uiText", id: "lbl-1", text: "Принять", variant: "body" },
          ],
          sendDataModel: false,
        },
      },
      error: null,
    });
  });

  it("renders the A2UI core when the surface loads", async () => {
    renderWithHost(<A2UIRenderer spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    await waitFor(() => expect(screen.getByTestId("a2ui-core")).toBeInTheDocument());
    expect(getMock).toHaveBeenCalledWith(
      "/workspaces/{id}/food/proposals/{pid}/a2ui",
      expect.objectContaining({ params: { path: { id: "space-1", pid: "p-1" } } }),
    );
  });

  it("calls apply on food.accept action", async () => {
    renderWithHost(<A2UIRenderer spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    await waitFor(() => expect(screen.getByTestId("a2ui-core")).toBeInTheDocument());
    fireEvent.click(screen.getByTestId("a2ui-action"));
    await waitFor(() =>
      expect(applyMock).toHaveBeenCalledWith({
        params: { path: { id: "space-1", pid: "p-1" } },
        body: { skip_memories: [] },
      }),
    );
  });

  it("falls back to typed card when surface fails to load", async () => {
    getMock.mockRejectedValue(new Error("down"));
    const { host } = renderWithHost(<A2UIRenderer spaceId="space-1" proposal={makeProposal()} currentUserId="user-1" />);
    await waitFor(() => expect(screen.getByTestId("typed-proposal-card")).toBeInTheDocument());
    expect(screen.getByText(/Заменю ужин пятницы на плов./)).toBeInTheDocument();
    expect(host.showAlert).not.toHaveBeenCalled();
  });
});
