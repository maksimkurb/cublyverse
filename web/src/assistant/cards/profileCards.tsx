// Ready card of the profile tools: the new access token, shown once.

import { useState } from "react";

import { copyToken } from "../../features/tokens/tokens";
import { useHost } from "../../host/HostContext";
import { IconCopy, IconKey } from "../../ui/icons";
import { AssistantCard } from "./AssistantCard";
import { UnreadableResult, type ToolCardProps } from "./env";
import { parseToken } from "./shapes";

/** `profile_token_create`. */
export function ProfileToken({ data }: ToolCardProps) {
  const host = useHost();
  const [copied, setCopied] = useState(false);
  const created = parseToken(data);
  if (!created) {
    throw new UnreadableResult();
  }
  async function copy() {
    if (!created) {
      return;
    }
    const ok = await copyToken(created.token);
    setCopied(ok);
    host.haptic(ok ? "success" : "error");
    if (!ok) {
      await host.showAlert("Не удалось скопировать. Выделите токен и скопируйте вручную.");
    }
  }
  return (
    <AssistantCard
      icon={IconKey}
      title="Токен создан"
      subtitle={created.name}
      actions={[{ label: copied ? "Скопировано" : "Скопировать", onClick: () => void copy() }]}
    >
      <div className="cv-card__secret">
        <code className="cv-card__token">{created.token}</code>
        <IconCopy size={16} aria-hidden="true" />
      </div>
      <p className="cv-card__note">Показывается один раз</p>
    </AssistantCard>
  );
}
