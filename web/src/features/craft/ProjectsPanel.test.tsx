import { within, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { makeFakeHost } from "../../test/fakeHost";
import { makeItem, makeMaterial, makeProject, makeWish, makeWorkspace } from "../../test/fixtures";
import { renderWithHost } from "../../test/render";
import { resetToastsForTests, ToastHost } from "../../ui/toasts";
import CraftScreen from "./CraftScreen";
import {
  useCraftCatalog,
  useCreateProject,
  useDeleteProject,
  useProject,
  useProjects,
  useRemoveProjectMaterial,
  useSetProjectMaterial,
  useShortageToWishlist,
  useUpdateProject,
  useUseProjectMaterial,
} from "./data";

// The page of a project keeps its name and menu in the header of the screen.
vi.mock("../workspaces/selection", () => ({
  useCurrentWorkspace: () => ({
    query: { isPending: false, isSuccess: true, isError: false, data: [makeWorkspace()], refetch: vi.fn() },
    workspaces: [makeWorkspace()],
    current: makeWorkspace(),
    select: vi.fn(),
  }),
  writeStoredWorkspaceID: vi.fn(),
}));
vi.mock("../workspaces/SpaceBar", () => ({ SpaceButton: () => null, SpaceState: () => null }));
vi.mock("./WarehouseSettings", () => ({ WarehouseSettings: () => null }));

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useProjects: vi.fn(),
    useProject: vi.fn(),
    useCreateProject: vi.fn(),
    useUpdateProject: vi.fn(),
    useDeleteProject: vi.fn(),
    useSetProjectMaterial: vi.fn(),
    useRemoveProjectMaterial: vi.fn(),
    useUseProjectMaterial: vi.fn(),
    useShortageToWishlist: vi.fn(),
    useCraftCatalog: vi.fn(),
  };
});

const projectsMock = vi.mocked(useProjects);
const projectMock = vi.mocked(useProject);
const createMock = vi.mocked(useCreateProject);
const updateMock = vi.mocked(useUpdateProject);
const deleteMock = vi.mocked(useDeleteProject);
const setMaterialMock = vi.mocked(useSetProjectMaterial);
const removeMaterialMock = vi.mocked(useRemoveProjectMaterial);
const useMaterialMock = vi.mocked(useUseProjectMaterial);
const shortageMock = vi.mocked(useShortageToWishlist);
const catalogMock = vi.mocked(useCraftCatalog);

function queryResult(overrides: Record<string, unknown>) {
  return {
    data: undefined,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  } as never;
}

type MutationStub = { mutateAsync: ReturnType<typeof vi.fn>; isPending?: boolean };

function mutation(result: unknown = undefined): MutationStub {
  return { mutateAsync: vi.fn().mockResolvedValue(result), isPending: false };
}

beforeEach(() => {
  vi.clearAllMocks();
  projectsMock.mockReturnValue(queryResult({ data: [makeProject({ material_count: 1, materials: [] })] }));
  projectMock.mockReturnValue(queryResult({ data: makeProject() }));
  catalogMock.mockReturnValue(queryResult({ data: [] }));
  createMock.mockReturnValue(mutation(makeProject()) as never);
  updateMock.mockReturnValue(mutation(makeProject()) as never);
  deleteMock.mockReturnValue(mutation() as never);
  setMaterialMock.mockReturnValue(mutation(makeProject()) as never);
  removeMaterialMock.mockReturnValue(mutation() as never);
  useMaterialMock.mockReturnValue(mutation(makeProject()) as never);
  shortageMock.mockReturnValue(mutation([makeWish()]) as never);
  resetToastsForTests();
  window.history.replaceState(null, "", "/app/craft?tab=projects");
});

function show(host = makeFakeHost()) {
  renderWithHost(
    <>
      <CraftScreen />
      <ToastHost />
    </>,
    host,
  );
}

/** Opens the row of the one project; the hero may name it too. */
function openProject() {
  fireEvent.click(screen.getByRole("button", { name: /Серьги «Майорка».*материал/ }));
}

describe("Projects", () => {
  it("lists projects and shows the materials of an opened project", () => {
    show();

    expect(within(screen.getByRole("list", { name: "Проекты" })).getByText(/1 материал/)).toHaveTextContent("1 материал · докупить 1");

    openProject();

    expect(screen.getByRole("heading", { name: "Серьги «Майорка»" })).toBeInTheDocument();
    expect(screen.getByText("Подарок на день рождения")).toBeInTheDocument();
    expect(screen.getByText("план 20 · взято 5 · есть 7 шт")).toBeInTheDocument();
    expect(screen.getByText("Нужно купить: 8 шт")).toBeInTheDocument();
  });

  it("withdraws material through the use dialog", async () => {
    const useMaterial = mutation(makeProject());
    useMaterialMock.mockReturnValue(useMaterial as never);

    show();
    openProject();
    fireEvent.click(screen.getByRole("button", { name: "Использовать: Жемчуг айвори 2 мм" }));

    fireEvent.change(screen.getByLabelText(/Сколько использовать/), { target: { value: "4" } });
    fireEvent.click(screen.getByRole("button", { name: "Использовать" }));

    await waitFor(() => expect(useMaterial.mutateAsync).toHaveBeenCalledTimes(1));
    expect(useMaterial.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id, project_id: makeProject().id, item_id: makeMaterial().item.id } },
      body: { qty: 4 },
    });
  });

  it("adds the project shortage to the wish list", async () => {
    const shortage = mutation([makeWish()]);
    shortageMock.mockReturnValue(shortage as never);

    show();
    openProject();
    fireEvent.click(screen.getByRole("button", { name: "Недостающее в закупки (1)" }));

    await waitFor(() => expect(shortage.mutateAsync).toHaveBeenCalledTimes(1));
    expect(shortage.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id, project_id: makeProject().id } },
    });
    expect(await screen.findByText("Добавлено в закупки: 1.")).toBeInTheDocument();
  });

  it("plans a catalogue item with the default quantity", async () => {
    const setMaterial = mutation(makeProject());
    setMaterialMock.mockReturnValue(setMaterial as never);
    catalogMock.mockReturnValue(queryResult({ data: [makeItem({ id: "new-item", name: "Бисер белый" })] }));

    show();
    openProject();
    fireEvent.click(screen.getByRole("button", { name: "Добавить материал" }));

    fireEvent.click(await screen.findByRole("button", { name: "Добавить материал: Бисер белый" }));

    await waitFor(() => expect(setMaterial.mutateAsync).toHaveBeenCalledTimes(1));
    expect(setMaterial.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id, project_id: makeProject().id, item_id: "new-item" } },
      body: { qty_planned: 1 },
    });
  });

  it("creates a project from the header action", async () => {
    const create = mutation(makeProject());
    createMock.mockReturnValue(create as never);

    show();
    fireEvent.click(screen.getByRole("button", { name: "Новый проект" }));
    fireEvent.change(screen.getByLabelText("Название"), { target: { value: "Браслет" } });
    fireEvent.click(screen.getByRole("button", { name: "Создать проект" }));

    await waitFor(() => expect(create.mutateAsync).toHaveBeenCalledTimes(1));
    expect(create.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id } },
      body: { name: "Браслет", notes: "" },
    });
  });

  it("removes a material that was not used at once, with a way back", async () => {
    const remove = mutation();
    removeMaterialMock.mockReturnValue(remove as never);
    const restore = mutation(makeProject());
    setMaterialMock.mockReturnValue(restore as never);
    projectMock.mockReturnValue(queryResult({ data: makeProject({ materials: [makeMaterial({ qty_used: 0 })] }) }));
    const host = makeFakeHost();
    show(host);
    openProject();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Жемчуг айвори 2 мм" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Убрать" }));

    await waitFor(() => expect(remove.mutateAsync).toHaveBeenCalledTimes(1));
    expect(host.showConfirm).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(restore.mutateAsync).toHaveBeenCalledTimes(1));
    expect(restore.mutateAsync.mock.calls[0][0]).toMatchObject({ body: { qty_planned: 20 } });
  });

  it("asks before it removes a material that was used", async () => {
    const remove = mutation();
    removeMaterialMock.mockReturnValue(remove as never);
    const host = makeFakeHost({ showConfirm: vi.fn(() => Promise.resolve(false)) });
    show(host);
    openProject();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Жемчуг айвори 2 мм" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Убрать" }));

    await waitFor(() => expect(host.showConfirm).toHaveBeenCalledTimes(1));
    expect(remove.mutateAsync).not.toHaveBeenCalled();
  });

  it("renames and deletes a project from the menu of its page", async () => {
    const update = mutation(makeProject());
    updateMock.mockReturnValue(update as never);
    const remove = mutation();
    deleteMock.mockReturnValue(remove as never);
    const host = makeFakeHost();
    show(host);
    openProject();

    fireEvent.click(screen.getByRole("button", { name: "Действия с проектом" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Изменить" }));
    fireEvent.change(screen.getByLabelText("Название"), { target: { value: "Клипсы" } });
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(update.mutateAsync).toHaveBeenCalledTimes(1));

    fireEvent.click(await screen.findByRole("button", { name: "Действия с проектом" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Удалить проект" }));
    await waitFor(() => expect(remove.mutateAsync).toHaveBeenCalledTimes(1));
    expect(host.showConfirm).toHaveBeenCalledTimes(1);
    expect(await screen.findByRole("button", { name: "Новый проект" })).toBeInTheDocument();
  });
});
