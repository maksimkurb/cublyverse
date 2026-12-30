import { useState } from "react";

import type { Project } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Menu } from "../../ui/controls";
import { useDeleteProject } from "./data";
import { EditProjectDialog } from "./ProjectDialogs";

/** «⋯» in the strip of a project page. */
export function ProjectMenu({ workspaceId, project, onDeleted }: { workspaceId: string; project: Project; onDeleted: () => void }) {
  const host = useHost();
  const remove = useDeleteProject();
  const [editing, setEditing] = useState(false);

  async function handleDelete() {
    if (!(await host.showConfirm(`Удалить проект «${project.name}»? Остатки на складе не изменятся.`))) {
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, project_id: project.id } } });
      host.haptic("success");
      onDeleted();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить проект: ${describeApiError(cause)}`);
    }
  }

  return (
    <>
      <Menu
        label="Действия с проектом"
        items={[
          { label: "Изменить", onSelect: () => setEditing(true) },
          { label: "Удалить проект", danger: true, onSelect: () => void handleDelete() },
        ]}
      />
      {editing && (
        <EditProjectDialog
          workspaceId={workspaceId}
          project={project}
          onClose={() => setEditing(false)}
          onDelete={() => void handleDelete()}
        />
      )}
    </>
  );
}
