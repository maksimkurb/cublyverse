import { useState } from "react";

import { api, type DeliveryMode, type Me } from "../api/client";
import { describeApiError } from "../api/errors";
import { useAuth } from "../auth/AuthProvider";
import TokensSection from "../features/tokens/TokensSection";
import { useWorkspacesQuery } from "../features/workspaces/data";
import { usePageTitle } from "../router/router";
import { useAnyVoiceAvailable } from "../features/food/livekit";
import { useRegisterVoiceFab } from "../ui/fabs";
import { Button, Notice, SelectField } from "../ui/controls";

/** Delivery modes in the order the user reads them. */
const DELIVERY_OPTIONS: ReadonlyArray<{ value: DeliveryMode; label: string }> = [
  { value: "telegram", label: "Только Telegram" },
  { value: "matrix", label: "Только Matrix" },
  { value: "telegram_then_matrix", label: "Telegram, а если он недоступен — Matrix" },
  { value: "all", label: "И в Telegram, и в Matrix" },
];

const SPACE_SECTIONS: ReadonlyArray<{ app: "reminders" | "food" | "warehouse"; title: string }> = [
  { app: "reminders", title: "Напоминания" },
  { app: "food", title: "Покушать" },
  { app: "warehouse", title: "Склад" },
];

/** One mini-app row of the spaces tile: its spaces, or a quiet placeholder. */
function SpaceGroup({ app, title }: { app: "reminders" | "food" | "warehouse"; title: string }) {
  const query = useWorkspacesQuery(app);
  const spaces = query.data ?? [];
  return (
    <div className="profile-space">
      <div className="profile-space__head">
        <span className="profile-space__app">{title}</span>
        {query.isPending && <span className="profile-space__meta">…</span>}
        {query.isError && <span className="profile-space__meta">не удалось</span>}
      </div>
      {spaces.map((space) => (
        <div className="profile-space__row" key={space.id}>
          <span className="profile-space__dot" aria-hidden="true" />
          <b>{space.name}</b>
          <span className="profile-space__meta">{space.personal ? "личное" : "общее"}</span>
        </div>
      ))}
      {query.isSuccess && spaces.length === 0 && <p className="profile-space__meta">Пространств нет.</p>}
    </div>
  );
}

/** Profile screen: user info, reminder delivery, bindings, spaces, tokens and browser logout. */
export default function ProfileScreen() {
  const { user, host, updateUser, signOut } = useAuth();
  usePageTitle("Профиль");
  const voiceAvailable = useAnyVoiceAvailable();
  useRegisterVoiceFab({ workspaceId: "", screen: "profile", week: "", available: voiceAvailable });

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function changeDelivery(mode: DeliveryMode) {
    if (mode === user.delivery_mode) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const { data, error: apiError, response } = await api.PATCH("/me", { body: { delivery_mode: mode } });
      if (data) {
        updateUser(data);
      } else {
        setError(apiError?.message ?? `Сервер ответил ошибкой ${response.status}`);
      }
    } catch (cause) {
      setError(describeApiError(cause));
    } finally {
      setBusy(false);
    }
  }

  async function logout() {
    setBusy(true);
    setError(null);
    try {
      await signOut();
    } catch (cause) {
      setError(describeApiError(cause));
      setBusy(false);
    }
  }

  const name = user.display_name?.trim() || "Профиль";
  const email = user.email?.trim();
  const initial = Array.from(name)[0]?.toUpperCase() ?? "?";

  return (
    <div className="page page--profile">
      <header className="page__head page__head--app">
        <div className="page__head-title">
          <span className="page__head-mark" aria-hidden="true" />
          <h1 className="page__title">Профиль</h1>
        </div>
        <span className="header-chip">
          <i aria-hidden="true" />
          {host.isTelegram ? "Telegram" : "Браузер"}
        </span>
      </header>

      <div className="bento bento--profile">
        <section className="card profile-hero bento__full" aria-label="Пользователь">
          <span className="profile-avatar" aria-hidden="true">
            {initial}
          </span>
          <div className="profile-hero__text">
            <h2 className="profile-name">{name}</h2>
            {email && <p className="profile-mail">{email}</p>}
          </div>
        </section>

        <section className="card profile-tile bento__full" aria-label="Доставка напоминаний">
          <SelectField
            label="Куда присылать напоминания"
            hint="Если выбранный мессенджер не привязан, напоминание придёт в привязанные."
            value={user.delivery_mode}
            disabled={busy}
            onChange={(event) => void changeDelivery(event.target.value as DeliveryMode)}
          >
            {DELIVERY_OPTIONS.map((option) => (
              <option value={option.value} key={option.value}>
                {option.label}
              </option>
            ))}
          </SelectField>
        </section>

        <section className="card profile-tile" aria-label="Привязанные аккаунты">
          <h2 className="profile-tile__title">Привязанные аккаунты</h2>
          {user.bindings.length === 0 && <p className="profile-tile__empty">Мессенджеры не привязаны.</p>}
          {user.bindings.map((binding) => (
            <div className="profile-binding" key={`${binding.platform}:${binding.remote_user_id}`}>
              <span className="profile-binding__dot" aria-hidden="true">
                {binding.platform === "telegram" ? "T" : "M"}
              </span>
              <div className="profile-binding__body">
                <span className="profile-binding__name">{platformLabel(binding.platform)}</span>
                <span className="profile-binding__id cv-mono">{binding.remote_user_id}</span>
              </div>
              <span className="profile-binding__since">с {formatDate(binding.verified_at)}</span>
            </div>
          ))}
        </section>

        <section className="card profile-tile" aria-label="Пространства">
          <h2 className="profile-tile__title">Пространства</h2>
          {SPACE_SECTIONS.map((section) => (
            <SpaceGroup key={section.app} app={section.app} title={section.title} />
          ))}
        </section>

        <div className="bento__full">
          <TokensSection />
        </div>
      </div>

      {error && <Notice tone="error">{error}</Notice>}

      {!host.isTelegram && (
        <Button block loading={busy} onClick={() => void logout()}>
          Выйти
        </Button>
      )}
    </div>
  );
}

function platformLabel(platform: Me["bindings"][number]["platform"]): string {
  switch (platform) {
    case "telegram":
      return "Telegram";
    case "matrix":
      return "Matrix";
    default:
      return platform;
  }
}

function formatDate(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  return date.toLocaleDateString("ru-RU");
}
