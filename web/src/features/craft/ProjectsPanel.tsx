import { useLayoutEffect, useRef, useState } from "react";

import type { ProjectMaterial } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { AddButton, Badge, Button, EmptyState, Menu, Skeleton } from "../../ui/controls";
import { FillRing } from "../../ui/kubi/Kubi";
import { pushToast } from "../../ui/toasts";
import { useProject, useProjects, useRemoveProjectMaterial, useSetProjectMaterial, useShortageToWishlist } from "./data";
import { formatQty, unitDisplay } from "./format";
import { LoadError } from "./LoadError";
import { AddMaterialDialog, CreateProjectDialog, SetMaterialDialog, UseMaterialDialog } from "./ProjectDialogs";
import { materialsCountLabel, needsLabel, shortageLabel } from "./project";
import { ItemRow } from "./rows";
import { addedWishesLabel } from "./wishlist";

/** One material: the plan, what was taken and what is at hand. */
function MaterialRow({
  material,
  busy,
  onUse,
  onPlan,
  onRemove,
}: {
  material: ProjectMaterial;
  busy: boolean;
  onUse: (material: ProjectMaterial) => void;
  onPlan: (material: ProjectMaterial) => void;
  onRemove: (material: ProjectMaterial) => void;
}) {
  const { item } = material;
  const planned = material.qty_planned == null ? "без плана" : `план ${formatQty(material.qty_planned)}`;
  const figures = `${planned} · взято ${formatQty(material.qty_used)} · есть ${formatQty(item.stock_qty)} ${unitDisplay(item.unit)}`;
  return (
    <ItemRow
      item={item}
      zoomable
      sub={figures}
      action={{ label: `Использовать: ${item.name}`, onClick: () => onUse(material) }}
      tail={
        <>
          {material.shortage > 0 && (
            <Badge tone="warn">
              <span aria-hidden="true">−{formatQty(material.shortage)}</span>
              <span className="cv-sr-only">Нужно купить: {shortageLabel(material)}</span>
            </Badge>
          )}
          <Menu
            label={`Действия: ${item.name}`}
            items={[
              { label: "Использовать", onSelect: () => onUse(material) },
              { label: "План", onSelect: () => onPlan(material) },
              { label: "Убрать", danger: true, disabled: busy, onSelect: () => onRemove(material) },
            ]}
          />
        </>
      }
    />
  );
}

/** The sheet of one project page; its name and menu are in the header. */
function ProjectDetail({ workspaceId, projectId, onBack }: { workspaceId: string; projectId: string; onBack: () => void }) {
  useHostBackButton(onBack);
  const host = useHost();
  const query = useProject(workspaceId, projectId);
  const shortage = useShortageToWishlist();
  const removeMaterial = useRemoveProjectMaterial();
  const restoreMaterial = useSetProjectMaterial();

  const [addOpen, setAddOpen] = useState(false);
  const [using, setUsing] = useState<ProjectMaterial | null>(null);
  const [planning, setPlanning] = useState<ProjectMaterial | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const project = query.data;

  async function handleShortage() {
    setNotice(null);
    try {
      const added = await shortage.mutateAsync({ params: { path: { id: workspaceId, project_id: projectId } } });
      setNotice(addedWishesLabel(added.length));
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить в закупки: ${describeApiError(cause)}`);
    }
  }

  async function handleRemove(material: ProjectMaterial) {
    const path = { id: workspaceId, project_id: projectId, item_id: material.item.id };
    // What was already taken cannot be written back, so ask first.
    const used = material.qty_used > 0;
    if (used && !(await host.showConfirm(`Убрать «${material.item.name}» из проекта? Учёт взятого пропадёт, остаток не изменится.`))) {
      return;
    }
    setRemoving(material.item.id);
    try {
      await removeMaterial.mutateAsync({ params: { path } });
      host.haptic("success");
      if (!used) {
        pushToast(`Убрано из проекта: ${material.item.name}`, {
          action: {
            label: "Вернуть",
            onPress: () =>
              void restoreMaterial
                .mutateAsync({ params: { path }, body: { qty_planned: material.qty_planned ?? null } })
                .catch((cause: unknown) => host.showAlert(`Не удалось вернуть материал: ${describeApiError(cause)}`)),
          },
        });
      }
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать материал: ${describeApiError(cause)}`);
    } finally {
      setRemoving(null);
    }
  }

  if (query.isPending) {
    return <Skeleton rows={4} />;
  }
  if (query.isError) {
    return (
      <div className="kb-stack">
        <LoadError what="проект" error={query.error} onRetry={() => void query.refetch()} />
      </div>
    );
  }
  if (!project) {
    return null;
  }

  return (
    <>
      <div className="kb-stack">
        {project.notes && <p className="craft-notes">{project.notes}</p>}
        {project.shortage_count > 0 && (
          <Button block onClick={() => void handleShortage()} loading={shortage.isPending}>
            Недостающее в закупки ({project.shortage_count})
          </Button>
        )}
        {notice && (
          <p className="page__state" role="status">
            {notice}
          </p>
        )}
        <AddButton onClick={() => setAddOpen(true)}>Добавить материал</AddButton>
      </div>

      {project.materials.length === 0 ? (
        <EmptyState title="Материалов пока нет">
          Нажмите «Добавить материал»: для каждого будут видны план, взятое, остаток и чего не хватает.
        </EmptyState>
      ) : (
        <ul className="kb-rows kb-rows--picture" aria-label="Материалы проекта">
          {project.materials.map((material) => (
            <MaterialRow
              key={material.item.id}
              material={material}
              busy={removing === material.item.id}
              onUse={setUsing}
              onPlan={setPlanning}
              onRemove={(value) => void handleRemove(value)}
            />
          ))}
        </ul>
      )}

      {addOpen && (
        <AddMaterialDialog
          workspaceId={workspaceId}
          projectId={projectId}
          existingItemIds={project.materials.map((material) => material.item.id)}
          onClose={() => setAddOpen(false)}
        />
      )}
      {using && <UseMaterialDialog workspaceId={workspaceId} projectId={projectId} material={using} onClose={() => setUsing(null)} />}
      {planning && <SetMaterialDialog workspaceId={workspaceId} projectId={projectId} material={planning} onClose={() => setPlanning(null)} />}
    </>
  );
}

/** The project list of one workspace, or the page of the selected project. */
export default function ProjectsPanel({
  workspaceId,
  selectedId,
  onSelect,
}: {
  workspaceId: string;
  selectedId: string | null;
  onSelect: (id: string | null) => void;
}) {
  const [createOpen, setCreateOpen] = useState(false);
  const query = useProjects(workspaceId);
  const listScroll = useRef(0);

  // A project opens from its top; going back returns to the same place of the list.
  useLayoutEffect(() => {
    if (selectedId) {
      document.documentElement.scrollTop = 0;
    } else if (listScroll.current > 0) {
      window.scrollTo(0, listScroll.current);
      listScroll.current = 0;
    }
  }, [selectedId]);

  if (selectedId) {
    return <ProjectDetail key={selectedId} workspaceId={workspaceId} projectId={selectedId} onBack={() => onSelect(null)} />;
  }

  const projects = query.data ?? [];

  return (
    <>
      <div className="kb-stack">
        <AddButton onClick={() => setCreateOpen(true)}>Новый проект</AddButton>
      </div>
      {query.isPending && <Skeleton rows={3} />}
      {query.isError && (
        <div className="kb-stack">
          <LoadError what="проекты" error={query.error} onRetry={() => void query.refetch()} />
        </div>
      )}
      {query.isSuccess && projects.length === 0 && (
        <EmptyState title="Проектов пока нет">
          Нажмите «Новый проект» — например, «Серьги» — и запланируйте материалы: приложение посчитает, чего не хватает.
        </EmptyState>
      )}

      {projects.length > 0 && (
        <ul className="kb-rows" aria-label="Проекты">
          {projects.map((project) => (
            <li className="kb-row" key={project.id}>
              <span className="kb-row__lead">
                <FillRing
                  fill={project.material_count > 0 ? (project.material_count - project.shortage_count) / project.material_count : 0}
                />
              </span>
              <button
                type="button"
                className="kb-row__main"
                onClick={() => {
                  listScroll.current = window.scrollY;
                  onSelect(project.id);
                }}
              >
                <span className="kb-row__title">{project.name}</span>
                <span className="kb-row__sub">
                  {materialsCountLabel(project.material_count)}
                  {needsLabel(project) !== "" && (
                    <>
                      {" · "}
                      <span className={project.shortage_count > 0 ? "craft-short" : undefined}>{needsLabel(project)}</span>
                    </>
                  )}
                </span>
              </button>
              <span className="kb-row__chevron" aria-hidden="true" />
            </li>
          ))}
        </ul>
      )}

      {createOpen && <CreateProjectDialog workspaceId={workspaceId} onClose={() => setCreateOpen(false)} />}
    </>
  );
}
