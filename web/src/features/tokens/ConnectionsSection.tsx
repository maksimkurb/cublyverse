import { useState } from "react";

import type { Connection } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Menu, Notice } from "../../ui/controls";
import { IconShare } from "../../ui/icons";
import { AccessSheet } from "./AccessSheet";
import { useConnectionsQuery, useRevokeConnection } from "./connections";
import { formatTokenDate } from "./tokens";

import "../../ui/rows.css";

/**
 * «Подключённые приложения»: MCP-клиенты, которым пользователь разрешил доступ
 * через OAuth. Отключение — из «⋯» или из окна, с одним вопросом. Раздел скрыт,
 * пока подключений нет, чтобы не пугать пустым списком тех, кто пользуется
 * только токенами.
 */
export function ConnectionsSection() {
  const host = useHost();
  const query = useConnectionsQuery();
  const revoke = useRevokeConnection();
  const [openedId, setOpenedId] = useState<string | null>(null);
  const [revoking, setRevoking] = useState<string | null>(null);

  async function handleRevoke(connection: Connection) {
    if (!(await host.showConfirm(`Отключить приложение «${connection.client_name}»? Ему придётся заново просить доступ.`))) {
      return;
    }
    setRevoking(connection.id);
    try {
      await revoke.mutateAsync({ params: { path: { id: connection.id } } });
      host.haptic("success");
      setOpenedId(null);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отключить приложение: ${describeApiError(cause)}`);
    } finally {
      setRevoking(null);
    }
  }

  if (query.isError) {
    return (
      <div className="kb-stack">
        <Notice tone="error">
          <span>
            Не удалось загрузить подключённые приложения: {describeApiError(query.error)}{" "}
            <button type="button" className="kb-link" onClick={() => void query.refetch()}>
              Повторить
            </button>
          </span>
        </Notice>
      </div>
    );
  }
  const connections = query.data;
  if (!connections || connections.length === 0) {
    return null;
  }
  const opened = connections.find((connection) => connection.id === openedId);

  return (
    <section aria-label="Подключённые приложения">
      <h2 className="kb-group">Подключённые приложения</h2>
      <ul className="kb-rows">
        {connections.map((connection) => (
          <li className="kb-row" key={connection.id}>
            <span className="kb-row__lead" aria-hidden="true">
              <IconShare />
            </span>
            <button type="button" className="kb-row__main" onClick={() => setOpenedId(connection.id)}>
              <span className="kb-row__title">{connection.client_name}</span>
              <span className="kb-row__sub">
                {connection.last_used_at ? `использовано ${formatTokenDate(connection.last_used_at)}` : "не использовалось"}
              </span>
            </button>
            <Menu
              label={`Действия с приложением ${connection.client_name}`}
              items={[{ label: "Отключить", danger: true, onSelect: () => void handleRevoke(connection) }]}
            />
          </li>
        ))}
      </ul>
      {opened && (
        <AccessSheet
          title={opened.client_name}
          scopes={opened.scopes}
          facts={[
            ["Подключено", formatTokenDate(opened.created_at)],
            ["Использовано", formatTokenDate(opened.last_used_at)],
          ]}
          onClose={() => setOpenedId(null)}
          remove={{ label: "Отключить приложение", onClick: () => void handleRevoke(opened), loading: revoking === opened.id }}
        />
      )}
    </section>
  );
}
