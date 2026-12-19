import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { api, type Me } from "../api/client";
import { makeFakeHost } from "../test/fakeHost";
import { renderWithHost } from "../test/render";
import ProfileScreen from "./ProfileScreen";

const user: Me = {
  id: "user-1",
  email: null,
  display_name: null,
  delivery_mode: "telegram_then_matrix",
  created_at: "2026-01-15T09:30:00Z",
  bindings: [],
};
const updateUser = vi.fn();

vi.mock("../auth/AuthProvider", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../auth/AuthProvider")>();
  return { ...actual, useAuth: () => ({ user, host: makeFakeHost(), updateUser, signOut: vi.fn() }) };
});
vi.mock("../features/tokens/TokensSection", () => ({ default: () => null }));
vi.mock("../features/workspaces/data", () => ({
  useWorkspacesQuery: () => ({ data: [], isPending: false, isError: false, isSuccess: true }),
}));

describe("ProfileScreen", () => {
  it("changes where reminders are delivered", async () => {
    const updated = { ...user, delivery_mode: "all" as const };
    const patch = vi.spyOn(api, "PATCH").mockResolvedValue({
      data: updated,
      error: undefined,
      response: new Response(),
    } as never);
    renderWithHost(<ProfileScreen />);

    expect(screen.getByRole("button", { name: "Голосовой ассистент Куби" })).toBeInTheDocument();
    const select = screen.getByLabelText("Куда присылать напоминания") as HTMLSelectElement;
    expect(select.value).toBe("telegram_then_matrix");
    fireEvent.change(select, { target: { value: "all" } });

    await waitFor(() => expect(updateUser).toHaveBeenCalledWith(updated));
    expect(patch).toHaveBeenCalledWith("/me", { body: { delivery_mode: "all" } });
  });
});
