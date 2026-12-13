import { useEffect, useState } from "react";

import { useOptionalUser } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { navigate, usePageTitle, useRoute } from "../../router/router";
import { Segmented } from "../../ui/controls";
import { IconSettings } from "../../ui/icons";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { CatalogPanel } from "./CatalogPanel";
import { useFoodPlan, useFoodPrefs, useMyFoodPrefs, useUpdateFoodPrefs } from "./data";
import { Onboarding } from "./Onboarding";
import { PantryPanel } from "./PantryPanel";
import { needsOnboarding } from "./prefs";
import { RecipeView, recipeRoute } from "./RecipeView";
import { type FoodSettingsSection, SECTION_TITLES, SettingsPanel } from "./SettingsPanel";
import { ShoppingPanel } from "./ShoppingPanel";
import { useFoodPresence, useFoodStream } from "./stream";
import type { FoodPresenceMember } from "./stream";
import { browserTimeZone, currentMonday } from "./week";
import { WeekPanel } from "./WeekPanel";

export type FoodTab = "week" | "recipes" | "shopping" | "pantry";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "pantry", label: "Дома" },
];

/** Route of the full-screen recipe view, with the plan slot when opened from the week. */
export function openRecipe(recipeId: string, day?: string, slot?: string): void {
  navigate(recipeRoute(recipeId, day, slot));
}

/** First letter for a presence avatar of another member; falls back to a dot. */
function presenceInitial(member: FoodPresenceMember): string {
  const name = member.display_name.trim();
  return name === "" ? "·" : Array.from(name)[0] ?? "·";
}

/**
 * Members with the module open, from the live stream. The current user is
 * never shown: a grey avatar alone in the header was the complaint.
 */
function PresenceBar({ members, selfId }: { members: FoodPresenceMember[]; selfId: string | null }) {
  const others = members.filter((member) => selfId === null || member.user_id !== selfId);
  if (others.length === 0) {
    return null;
  }
  const names = others.map((member) => member.display_name.trim() || "Участник").join(", ");
  return (
    <div className="food-presence" role="group" aria-label={`Сейчас в разделе: ${names}`}>
      {others.map((member) => (
        <span key={member.user_id} className="food-presence__avatar" title={member.display_name.trim() || "Участник"}>
          {presenceInitial(member)}
        </span>
      ))}
    </div>
  );
}

/**
 * «Покушать»: week plan, catalogue, «Дома» and «Купить», onboarding and
 * settings. The week tab is the home; a dish opens the full-screen recipe
 * view (`/food/recipe/…`); the gear opens the settings root
 * (`/food/settings/…`). The live stream of the current week feeds presence
 * and toasts; panels join the stream of the week they show.
 */
export default function FoodScreen() {
  const [tab, setTab] = useState<FoodTab>("week");
  const route = useRoute();
  usePageTitle("Покушать");

  const host = useHost();
  const self = useOptionalUser();
  const space = useCurrentWorkspace("food");
  const current = space.current;
  const prefs = useFoodPrefs(current?.id ?? "");
  const myPrefs = useMyFoodPrefs(current?.id ?? "");
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const week = currentMonday(timeZone);
  useFoodStream(current?.id ?? "", current ? week : null);
  const presence = useFoodPresence(current?.id ?? "", current ? week : null);
  const updatePrefs = useUpdateFoodPrefs();

  // The client never asks for a time zone: the browser one wins silently.
  useEffect(() => {
    if (current && prefs.data && prefs.data.timezone !== browserTimeZone()) {
      updatePrefs.mutate({ params: { path: { id: current.id } }, body: { timezone: browserTimeZone() } });
    }
    // Runs when the prefs first load.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current?.id, prefs.data?.timezone]);

  const showOnboarding =
    current !== undefined &&
    current !== null &&
    !prefs.isPending &&
    !myPrefs.isPending &&
    prefs.data !== undefined &&
    prefs.data !== null &&
    needsOnboarding(prefs.data, myPrefs.data ?? null);

  const sub = route === "/food" || route === "/" ? "" : route.startsWith("/food/") ? route.slice("/food".length) : "";
  const recipeMatch = sub.startsWith("/recipe/") ? decodeURIComponent(sub.slice("/recipe/".length).split("?")[0]) : null;
  const settingsMatch = sub === "/settings" || sub.startsWith("/settings/") ? sub.slice("/settings".length) || "/" : null;
  const settingsSection = (() => {
    if (settingsMatch === null || settingsMatch === "/") {
      return null;
    }
    const id = settingsMatch.slice(1).split("/")[0];
    return (Object.keys(SECTION_TITLES) as FoodSettingsSection[]).includes(id as FoodSettingsSection)
      ? (id as FoodSettingsSection)
      : null;
  })();

  const query = new URLSearchParams(typeof window === "undefined" ? "" : window.location.search);
  const recipeDay = query.get("day");
  const recipeSlot = query.get("slot");
  const plan = useFoodPlan(current?.id ?? "", current && recipeMatch ? week : null);
  const recipeEntry =
    recipeMatch && recipeDay && recipeSlot
      ? (plan.data?.entries ?? []).find((entry) => entry.day === recipeDay && entry.slot === recipeSlot) ?? null
      : null;

  function closeSubpage() {
    host.haptic("selection");
    navigate("/food");
  }

  return (
    <div className="page">
      {recipeMatch === null && (
        <header className="page__head page__head--food">
          <div className="food-tabs">
            <Segmented label="Раздел" value={tab} options={TABS} onChange={setTab} />
          </div>
          <SpaceButton app="food" space={space} iconOnly />
          <PresenceBar members={presence} selfId={self?.id ?? null} />
          {settingsMatch === null && (
            <button type="button" className="cv-iconbtn" aria-label="Настройки" onClick={() => navigate("/food/settings")}>
              <IconSettings />
            </button>
          )}
        </header>
      )}

      <SpaceState app="food" space={space} />

      {current && showOnboarding && prefs.data && (
        <Onboarding workspaceId={current.id} prefs={prefs.data} myPrefs={myPrefs.data ?? null} onDone={() => setTab("week")} />
      )}

      {current && !showOnboarding && recipeMatch !== null && (
        <RecipeView
          key={recipeMatch}
          workspaceId={current.id}
          recipeId={recipeMatch}
          entry={recipeEntry}
          onClose={closeSubpage}
        />
      )}

      {current && !showOnboarding && recipeMatch === null && settingsMatch !== null && (
        <SettingsPanel key={current.id} workspaceId={current.id} section={settingsSection} />
      )}

      {current && !showOnboarding && recipeMatch === null && settingsMatch === null && (
        <>
          {tab === "week" && <WeekPanel key={current.id} workspaceId={current.id} />}
          {tab === "recipes" && <CatalogPanel key={current.id} workspaceId={current.id} />}
          {tab === "shopping" && <ShoppingPanel key={current.id} workspaceId={current.id} />}
          {tab === "pantry" && <PantryPanel key={current.id} workspaceId={current.id} />}
        </>
      )}
    </div>
  );
}
