import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithHost } from "../../test/render";
import { ReminderEditor } from "./ReminderEditor";

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

const create = vi.hoisted(() => vi.fn());
vi.mock("./data", () => ({
  useCreateReminder: () => ({ mutateAsync: create }),
  useUpdateReminder: () => ({ mutateAsync: vi.fn() }),
  useDeleteReminder: () => ({ mutateAsync: vi.fn() }),
}));
vi.mock("../workspaces/data", () => ({ useWorkspaceMembers: () => ({ data: [] }) }));

function save() {
  renderWithHost(<ReminderEditor mode="create" spaceId="s" currentUserId="me" onClose={vi.fn()} onFinished={vi.fn()} />);
  fireEvent.change(screen.getByLabelText("Что напомнить"), { target: { value: "Полить цветы" } });
  fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
}

beforeEach(() => {
  react.mockReset();
  create.mockReset();
});

describe("ReminderEditor: Kubi", () => {
  it("nods after a reminder is created", async () => {
    create.mockResolvedValue({});
    save();
    await waitFor(() => expect(react).toHaveBeenCalledWith("nod"));
    expect(react).toHaveBeenCalledTimes(1);
  });

  it("shakes its head when saving fails", async () => {
    create.mockRejectedValue(new Error("boom"));
    save();
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).not.toHaveBeenCalledWith("nod");
  });
});
