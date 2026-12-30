import { useEffect, useState } from "react";

import type { APIToken, CreatedToken } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { AddButton, Badge, EmptyState, Menu, Notice, Skeleton } from "../../ui/controls";
import { IconCheck, IconCopy, IconKey, IconShare } from "../../ui/icons";
import { AccessSheet } from "./AccessSheet";
import { ConnectionsSection } from "./ConnectionsSection";
import { TokenCreateDialog } from "./TokenCreateDialog";
import { TokenRevealDialog } from "./TokenRevealDialog";
import { useRevokeToken, useTokensQuery } from "./data";
import { copyToken, expiryLabel, formatTokenDate, prefixLabel, tokenState, tokenStateLabel } from "./tokens";

import "../../ui/rows.css";

/**
 * The MCP part of the profile: the endpoint and the personal access tokens used by
 * MCP clients and scripts. A row opens the rights and dates of a token; revoking
 * asks once. The plaintext appears only in the reveal dialog right after creation.
 */
export default function TokensSection() {
  const host = useHost();

  const query = useTokensQuery();
  const revoke = useRevokeToken();

  const [createOpen, setCreateOpen] = useState(false);
  const [revealed, setRevealed] = useState<CreatedToken | null>(null);
  const [openedId, setOpenedId] = useState<string | null>(null);
  const [revoking, setRevoking] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const mcpUrl = `${window.location.origin}/mcp`;

  async function copyMcpUrl() {
    const ok = await copyToken(mcpUrl);
    setCopied(ok);
    host.haptic(ok ? "success" : "error");
  }

  // The copied checkmark is a brief confirmation, not a permanent state.
  useEffect(() => {
    if (!copied) {
      return;
    }
    const timer = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(timer);
  }, [copied]);

  async function handleRevoke(token: APIToken) {
    if (!(await host.showConfirm(`Отозвать токен «${token.name}»? Программы с ним сразу потеряют доступ, вернуть его нельзя.`))) {
      return;
    }
    setRevoking(token.id);
    try {
      await revoke.mutateAsync({ params: { path: { id: token.id } } });
      host.haptic("success");
      setOpenedId(null);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отозвать токен: ${describeApiError(cause)}`);
    } finally {
      setRevoking(null);
    }
  }

  const tokens = query.data;
  const opened = tokens?.find((token) => token.id === openedId);

  return (
    <section aria-label="Токены и MCP">
      <h2 className="kb-group">Токены и MCP</h2>
      <ul className="kb-rows" aria-label="MCP-сервер">
        <li className="kb-row">
          <span className="kb-row__lead" aria-hidden="true">
            <IconShare />
          </span>
          <span className="kb-row__main">
            <span className="kb-row__title">Адрес MCP</span>
            <span className="kb-row__sub kb-row__sub--wrap">{mcpUrl}</span>
          </span>
          <button
            type="button"
            className="cv-iconbtn"
            aria-label={copied ? "Адрес MCP скопирован" : "Скопировать адрес MCP"}
            onClick={() => void copyMcpUrl()}
          >
            {copied ? <IconCheck /> : <IconCopy />}
          </button>
        </li>
      </ul>

      <div className="kb-stack">
        <p className="cv-field__hint">
          Токены нужны внешним клиентам: MCP (Streamable HTTP), скриптам, автоматизации. Они работают от вашего имени и
          ограничены выбранными областями доступа. Клиент передаёт токен в заголовке Authorization.
        </p>
        <AddButton onClick={() => setCreateOpen(true)}>Новый токен</AddButton>
        {query.isError && (
          <Notice tone="error">
            <span>
              Не удалось загрузить токены: {describeApiError(query.error)}{" "}
              <button type="button" className="kb-link" onClick={() => void query.refetch()}>
                Повторить
              </button>
            </span>
          </Notice>
        )}
      </div>

      {query.isPending && <Skeleton rows={2} />}

      {query.isSuccess && tokens && tokens.length === 0 && (
        <EmptyState title="Нет токенов">Создайте токен, чтобы подключить Claude Code или другой MCP-клиент</EmptyState>
      )}

      {tokens && tokens.length > 0 && (
        <ul className="kb-rows" aria-label="Токены">
          {tokens.map((token) => {
            const state = tokenState(token);
            const active = state === "active";
            return (
              <li className="kb-row" key={token.id}>
                <span className="kb-row__lead" aria-hidden="true">
                  <IconKey />
                </span>
                <button type="button" className="kb-row__main" onClick={() => setOpenedId(token.id)}>
                  <span className="kb-row__title">{token.name}</span>
                  <span className="kb-row__sub kb-row__sub--wrap">
                    {!active && <Badge>{tokenStateLabel(state)}</Badge>}{" "}
                    {token.last_used_at ? `использован ${formatTokenDate(token.last_used_at)}` : "не использовался"}
                    {active && ` · ${expiryLabel(token).toLowerCase()}`}
                  </span>
                </button>
                {active && (
                  <Menu
                    label={`Действия с токеном ${token.name}`}
                    items={[{ label: "Отозвать", danger: true, onSelect: () => void handleRevoke(token) }]}
                  />
                )}
              </li>
            );
          })}
        </ul>
      )}

      <ConnectionsSection />

      {opened && (
        <AccessSheet
          title={opened.name}
          scopes={opened.scopes}
          facts={[
            ["Состояние", tokenStateLabel(tokenState(opened))],
            ["Начало токена", prefixLabel(opened.prefix)],
            ["Создан", formatTokenDate(opened.created_at)],
            ["Использован", formatTokenDate(opened.last_used_at)],
            ["Срок действия", expiryLabel(opened)],
          ]}
          onClose={() => setOpenedId(null)}
          remove={
            tokenState(opened) === "active"
              ? { label: "Отозвать токен", onClick: () => void handleRevoke(opened), loading: revoking === opened.id }
              : undefined
          }
        />
      )}

      {createOpen && (
        <TokenCreateDialog
          onClose={() => setCreateOpen(false)}
          onCreated={(created) => {
            setCreateOpen(false);
            setRevealed(created);
          }}
        />
      )}

      {revealed && <TokenRevealDialog created={revealed} onClose={() => setRevealed(null)} />}
    </section>
  );
}
