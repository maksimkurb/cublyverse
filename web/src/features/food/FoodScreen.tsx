import { useState } from "react";

import { usePageTitle } from "../../router/router";
import { Button, Segmented } from "../../ui/controls";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { CatalogPanel } from "./CatalogPanel";
import { useFoodPrefs, useMyFoodPrefs } from "./data";
import { ListsPanel } from "./ListsPanel";
import { Onboarding } from "./Onboarding";
import { needsOnboarding } from "./prefs";
import { SettingsPanel } from "./SettingsPanel";
import { dismissFoodToast, useFoodPresence, useFoodStream, useFoodToasts, type FoodPresenceMember } from "./stream";
import { browserTimeZone, currentMonday } from "./week";
import { WeekPanel } from "./WeekPanel";

type FoodTab = "week" | "recipes" | "shopping" | "settings";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "settings", label: "Настройки" },
];

/** First letter for the presence avatar; falls back to a dot. */
function presenceInitial(member: FoodPresenceMember): string {
  const name = member.display_name.trim();
  return name === "" ? "·" : Array.from(name)[0] ?? "·";
}

/** Members with the module open, from the live stream. */
function PresenceBar({ members }: { members: FoodPresenceMember[] }) {
  if (members.length === 0) {
    return null;
  }
  const names = members.map((member) => member.display_name.trim() || "Участник").join(", ");
  return (
    <div className="food-presence" role="group" aria-label={`Сейчас в разделе: ${names}`}>
      {members.map((member) => (
        <span key={member.user_id} className="food-presence__avatar" title={member.display_name.trim() || "Участник"}>
          {presenceInitial(member)}
        </span>
      ))}
    </div>
  );
}

/**
 * «Покушать»: week plan, catalogue, «Дома» and «Купить», onboarding and settings.
 * The live stream of the current week feeds presence and toasts; panels join
 * the stream of the week they show.
 */
export default function FoodScreen() {
  const [tab, setTab] = useState<FoodTab>("week");
  usePageTitle("Покушать");

  const space = useCurrentWorkspace("food");
  const current = space.current;
  const prefs = useFoodPrefs(current?.id ?? "");
  const myPrefs = useMyFoodPrefs(current?.id ?? "");
  const week = currentMonday(prefs.data?.timezone ?? browserTimeZone());
  useFoodStream(current?.id ?? "", current ? week : null);
  const presence = useFoodPresence(current?.id ?? "", current ? week : null);
  const toasts = useFoodToasts();
  const showOnboarding =
    current !== undefined &&
    current !== null &&
    !prefs.isPending &&
    !myPrefs.isPending &&
    prefs.data !== undefined &&
    prefs.data !== null &&
    needsOnboarding(prefs.data, myPrefs.data ?? null);

  return (
    <div className="page">
      <header className="page__head page__head--bar">
        <h1 className="page__title">Покушать</h1>
        <SpaceButton app="food" space={space} />
        <PresenceBar members={presence} />
      </header>

      <SpaceState app="food" space={space} />

      {toasts.length > 0 && (
        <ul className="food-toasts" aria-live="polite">
          {toasts.map((toast) => (
            <li key={toast.id} className="food-toast" role="status">
              <span>{toast.text}</span>
              <Button size="s" variant="ghost" aria-label={`Скрыть: ${toast.text}`} onClick={() => dismissFoodToast(toast.id)}>
                Скрыть
              </Button>
            </li>
          ))}
        </ul>
      )}

      {current && showOnboarding && prefs.data && (
        <Onboarding workspaceId={current.id} prefs={prefs.data} myPrefs={myPrefs.data ?? null} onDone={() => setTab("week")} />
      )}

      {current && !showOnboarding && (
        <>
          <div className="food-tabs">
            <Segmented label="Раздел" value={tab} options={TABS} onChange={setTab} />
          </div>
          {tab === "week" && <WeekPanel key={current.id} workspaceId={current.id} />}
          {tab === "recipes" && <CatalogPanel key={current.id} workspaceId={current.id} />}
          {tab === "shopping" && <ListsPanel key={current.id} workspaceId={current.id} />}
          {tab === "settings" && <SettingsPanel key={current.id} workspaceId={current.id} />}
        </>
      )}
    </div>
  );
}
