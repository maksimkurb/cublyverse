import { useState } from "react";

import { api, type DeliveryMode, type Me, type Module, type UpdateMeRequest } from "../api/client";
import { describeApiError } from "../api/errors";
import { useAuth } from "../auth/AuthProvider";
import { features } from "../features/registry";
import TokensSection from "../features/tokens/TokensSection";
import { useWorkspacesQuery } from "../features/workspaces/data";
import { usePageTitle } from "../router/router";
import { useAnyVoiceAvailable } from "../features/food/livekit";
import { useRegisterVoiceFab } from "../ui/fabs";
import { Button, Notice, SelectField, Switch } from "../ui/controls";
import { HeroHeader } from "../ui/HeroHeader";
import { Kubi } from "../ui/kubi/Kubi";
import { MascotPicker } from "../ui/kubi/MascotPicker";
import { DEFAULT_MASCOT } from "../ui/kubi/mascot";
import { kubiReact } from "../ui/kubi/motion";
import type { Mascot } from "../ui/kubi/voxels";

import "../ui/rows.css";
import "./profile.css";

/** Delivery modes in the order the user reads them. */
const DELIVERY_OPTIONS: ReadonlyArray<{ value: DeliveryMode; label: string }> = [
  { value: "telegram", label: "Только Telegram" },
  { value: "matrix", label: "Только Matrix" },
  { value: "telegram_then_matrix", label: "Telegram, а если он недоступен — Matrix" },
  { value: "all", label: "И в Telegram, и в Matrix" },
];

/** What a section is for: shown under its switch. */
const MODULE_HINTS: Record<Module, string> = {
  reminders: "напоминания и списки дел",
  craft: "запасы, покупки и проекты",
  food: "меню, рецепты и продукты",
  health: "давление, сахар и вес",
};

const SPACE_SECTIONS: ReadonlyArray<{ app: "reminders" | "food" | "warehouse"; module: Module; title: string }> = [
  { app: "reminders", module: "reminders", title: "Напоминания" },
  { app: "food", module: "food", title: "Покушать" },
  { app: "warehouse", module: "craft", title: "Склад" },
];

/** The spaces of one mini-app as rows, or a quiet placeholder. */
function SpaceGroup({ app, title }: { app: "reminders" | "food" | "warehouse"; title: string }) {
  const query = useWorkspacesQuery(app);
  const spaces = query.data ?? [];
  const note = query.isPending ? "…" : query.isError ? "не удалось" : spaces.length === 0 ? "Пространств нет." : null;
  return (
    <>
      {note !== null && (
        <li className="kb-row">
          <span className="kb-row__lead" aria-hidden="true">
            <span className="profile-lead">{title.charAt(0)}</span>
          </span>
          <span className="kb-row__main">
            <span className="kb-row__title">{title}</span>
            <span className="kb-row__sub">{note}</span>
          </span>
        </li>
      )}
      {spaces.map((space) => (
        <li className="kb-row" key={space.id}>
          <span className="kb-row__lead" aria-hidden="true">
            <span className="profile-lead">{title.charAt(0)}</span>
          </span>
          <span className="kb-row__main">
            <span className="kb-row__title">{space.name}</span>
            <span className="kb-row__sub">
              {title}, {space.personal ? "личное" : "общее"}
            </span>
          </span>
        </li>
      ))}
    </>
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

  async function saveSettings(body: UpdateMeRequest) {
    setBusy(true);
    setError(null);
    try {
      const { data, error: apiError, response } = await api.PATCH("/me", { body });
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

  function changeDelivery(mode: DeliveryMode) {
    if (mode !== user.delivery_mode) {
      void saveSettings({ delivery_mode: mode });
    }
  }

  function showModule(id: string, visible: boolean) {
    host.haptic("selection");
    const others = user.disabled_modules.filter((module) => module !== id);
    void saveSettings({ disabled_modules: visible ? others : [...others, id as Module] });
  }

  async function changeMascot(mascot: Mascot) {
    host.haptic("selection");
    await saveSettings({ mascot });
    kubiReact("spin");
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
  const spaceSections = SPACE_SECTIONS.filter((section) => !user.disabled_modules.includes(section.module));
  return (
    <div className="page page--profile">
      <HeroHeader
        above={
          <div className="cv-section-tabs cv-section-tabs--brand" aria-hidden="true">
            <span className="cv-wordmark">cublyverse</span>
          </div>
        }
        title="Профиль"
        shortTitle={name}
        heroTitle={name}
        heroText={email}
        visual={<Kubi app="profile" mood="wink" fill={1} />}
        right={<span className="profile-host">{host.isTelegram ? "Telegram" : "Браузер"}</span>}
        sheetClassName="profile-sheet"
      >
        <section aria-label="Разделы в меню">
          <h2 className="kb-group">Разделы в меню</h2>
          <ul className="kb-rows">
            {features.map(({ id, title, icon: Icon }) => (
              <li className="kb-row" key={id}>
                <span className="kb-row__lead" aria-hidden="true">
                  <Icon size={22} />
                </span>
                <span className="kb-row__main">
                  <span className="kb-row__title">{title}</span>
                  <span className="kb-row__sub">{MODULE_HINTS[id as Module]}</span>
                </span>
                <Switch
                  aria-label={`Показывать в меню: ${title}`}
                  checked={!user.disabled_modules.includes(id as Module)}
                  disabled={busy}
                  onCheckedChange={(checked) => showModule(id, checked)}
                />
              </li>
            ))}
          </ul>
          <p className="profile-note">Выключенный раздел пропадёт из меню. Данные сохранятся, напоминания продолжат приходить.</p>
        </section>

        <section aria-label="Облик Куби">
          <h2 className="kb-group">Как выглядит Куби</h2>
          <div className="profile-field">
            <MascotPicker app="profile" value={user.mascot ?? DEFAULT_MASCOT} disabled={busy} onChange={(mascot) => void changeMascot(mascot)} />
          </div>
        </section>

        <section aria-label="Доставка напоминаний">
          <h2 className="kb-group">Напоминания приходят</h2>
          <div className="profile-field">
            <SelectField
              label="Куда присылать напоминания"
              hint="Если выбранный мессенджер не привязан, напоминание придёт в привязанные."
              value={user.delivery_mode}
              disabled={busy}
              onChange={(event) => changeDelivery(event.target.value as DeliveryMode)}
            >
              {DELIVERY_OPTIONS.map((option) => (
                <option value={option.value} key={option.value}>
                  {option.label}
                </option>
              ))}
            </SelectField>
          </div>
        </section>

        <section aria-label="Привязанные аккаунты">
          <h2 className="kb-group">Привязанные аккаунты</h2>
          {user.bindings.length === 0 && <p className="profile-empty">Мессенджеры не привязаны.</p>}
          <ul className="kb-rows">
            {user.bindings.map((binding) => (
              <li className="kb-row" key={`${binding.platform}:${binding.remote_user_id}`}>
                <span className="kb-row__lead" aria-hidden="true">
                  <span className="profile-lead">{binding.platform === "telegram" ? "T" : "M"}</span>
                </span>
                <span className="kb-row__main">
                  <span className="kb-row__title">{platformLabel(binding.platform)}</span>
                  <span className="kb-row__sub cv-mono">{binding.remote_user_id}</span>
                </span>
                <span className="kb-row__value">с {formatDate(binding.verified_at)}</span>
              </li>
            ))}
          </ul>
        </section>

        {spaceSections.length > 0 && (
          <section aria-label="Пространства">
            <h2 className="kb-group">Пространства</h2>
            <ul className="kb-rows">
              {spaceSections.map((section) => (
                <SpaceGroup key={section.app} app={section.app} title={section.title} />
              ))}
            </ul>
          </section>
        )}

        <TokensSection />

        {error && (
          <div className="kb-stack">
            <Notice tone="error">{error}</Notice>
          </div>
        )}

        {!host.isTelegram && (
          <div className="kb-stack">
            <Button block loading={busy} onClick={() => void logout()}>
              Выйти
            </Button>
          </div>
        )}
      </HeroHeader>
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
