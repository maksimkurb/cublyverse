import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { ListsPanel } from "./ListsPanel";
import { PantryPanel } from "./PantryPanel";
import { ShoppingPanel } from "./ShoppingPanel";

vi.mock("./PantryPanel", () => ({ PantryPanel: () => <div data-testid="pantry" /> }));
vi.mock("./ShoppingPanel", () => ({ ShoppingPanel: () => <div data-testid="shopping" /> }));

void PantryPanel;
void ShoppingPanel;

describe("ListsPanel", () => {
  it("opens on «Купить» and switches to «Дома»", () => {
    const host = makeFakeHost();
    renderWithHost(<ListsPanel workspaceId="space-1" />, host);

    expect(screen.getByTestId("shopping")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Дома" }));
    expect(screen.getByTestId("pantry")).toBeInTheDocument();
  });
});
