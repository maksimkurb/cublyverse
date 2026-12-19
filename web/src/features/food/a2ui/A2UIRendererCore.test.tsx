import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { A2UIRendererCore } from "./A2UIRendererCore";
import type { FoodProposalA2UI } from "../../../api/client";

const surface: FoodProposalA2UI = {
  version: "1.0",
  createSurface: {
    surfaceId: "food-proposal-p-1",
    catalogId: "https://cublyverse.maksimkurb.dev/catalog/food/v1",
    components: [
      { component: "Card", id: "root", child: "colMain" },
      { component: "Column", id: "colMain", children: ["txtExplain", "colActions"], justify: "start", align: "start" },
      { component: "Text", id: "txtExplain", text: "Заменю ужин пятницы на плов.", variant: "body" },
      { component: "Column", id: "colActions", children: ["btnAccept"], justify: "start", align: "start" },
      { component: "Text", id: "btnAcceptLabel", text: "Принять", variant: "body" },
      {
        component: "Button",
        id: "btnAccept",
        child: "btnAcceptLabel",
        variant: "primary",
        action: { event: { name: "food.accept", context: { proposal_id: "p-1", action: "accept" }, userMessage: "Принять" } },
      },
    ],
    sendDataModel: false,
  },
};

describe("A2UIRendererCore", () => {
  it("renders the catalog components and dispatches the action context", async () => {
    const onAction = vi.fn();
    render(<A2UIRendererCore surface={surface} onAction={onAction} />);

    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Принять" }));
    await waitFor(() =>
      expect(onAction).toHaveBeenCalledWith("food.accept", { proposal_id: "p-1", action: "accept" }),
    );
  });

  it("calls onError for an invalid surface", async () => {
    const onError = vi.fn();
    render(
      <A2UIRendererCore
        surface={{ ...surface, createSurface: { ...surface.createSurface, components: [] } }}
        onAction={vi.fn()}
        onError={onError}
      />,
    );
    await waitFor(() => expect(onError).toHaveBeenCalled());
  });

  it("rejects a surface whose action column points at missing button ids", async () => {
    const onError = vi.fn();
    const broken = {
      ...surface,
      createSurface: {
        ...surface.createSurface,
        components: (surface.createSurface.components ?? []).map((comp) =>
          comp.id === "colActions"
            ? { ...comp, children: ["btnGhost"] }
            : comp,
        ),
      },
    } as unknown as FoodProposalA2UI;
    render(<A2UIRendererCore surface={broken} onAction={vi.fn()} onError={onError} />);
    await waitFor(() => expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining("btnGhost") })));
  });

  it("renders a Row of action buttons as one horizontal group", async () => {
    const rowSurface = {
      ...surface,
      createSurface: {
        ...surface.createSurface,
        components: [
          { component: "Card", id: "root", child: "colMain" },
          { component: "Column", id: "colMain", children: ["txtExplain", "rowActions"] },
          { component: "Text", id: "txtExplain", text: "Заменю ужин пятницы на плов.", variant: "body" },
          { component: "Row", id: "rowActions", children: ["btnAccept", "btnReject"] },
          { component: "Text", id: "btnAcceptLabel", text: "Принять", variant: "body" },
          { component: "Button", id: "btnAccept", child: "btnAcceptLabel", variant: "primary" },
          { component: "Text", id: "btnRejectLabel", text: "Отклонить", variant: "body" },
          { component: "Button", id: "btnReject", child: "btnRejectLabel", variant: "outline" },
        ],
      },
    } as unknown as FoodProposalA2UI;
    render(<A2UIRendererCore surface={rowSurface} onAction={vi.fn()} />);

    expect(await screen.findByText("Заменю ужин пятницы на плов.")).toBeInTheDocument();
    const accept = screen.getByRole("button", { name: "Принять" });
    const reject = screen.getByRole("button", { name: "Отклонить" });
    expect(accept.closest(".food-a2ui__row")).not.toBeNull();
    expect(reject.closest(".food-a2ui__row")).toBe(accept.closest(".food-a2ui__row"));
  });
});
