import { useEffect, useState } from "react";

import { useOptionalUser } from "../../auth/AuthProvider";
import { useHost } from "../../host/HostContext";
import { navigate, setQueryParam, usePageTitle, useRoute } from "../../router/router";
import { Segmented } from "../../ui/controls";
import { useFabAction, useRegisterVoiceFab } from "../../ui/fabs";
import { IconSettings } from "../../ui/icons";
import { useCurrentWorkspace } from "../workspaces/selection";
import { SpaceState } from "../workspaces/SpaceBar";
import { CatalogPanel } from "./CatalogPanel";
import { FoodChrome, FoodFrame, type FoodChromeValue } from "./chrome";
import { useFoodPlan, useFoodPrefs, useMyFoodPrefs, useUpdateFoodPrefs } from "./data";
import { useAnyVoiceAvailable } from "./livekit";
import { Onboarding } from "./Onboarding";
import { PantryPanel } from "./PantryPanel";
import { needsOnboarding } from "./prefs";
import { ReceiptFab } from "./ReceiptFab";
import { RecipeView, recipeRoute } from "./RecipeView";
import { type FoodSettingsSection, SECTION_TITLES, SettingsPanel } from "./SettingsPanel";
import { ShoppingPanel } from "./ShoppingPanel";
import { useFoodPresence, useFoodStream } from "./stream";
import type { FoodPresenceMember } from "./stream";
import { browserTimeZone, currentMonday, mondayOfISO } from "./week";
import type { FoodVoiceScreen } from "./voice";
import { ActiveTimers } from "./timers";
import { WeekPanel } from "./WeekPanel";

export type FoodTab = "week" | "recipes" | "shopping" | "pantry";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "pantry", label: "Дома" },
];

const TAB_VALUES: readonly FoodTab[] = TABS.map((tab) => tab.value);

/**
 * Week from a `?week=YYYY-MM-DD` deep link: any valid calendar day is
 * normalized to its Monday; a broken value is ignored so the panel opens the
 * current week.
 */
export function shoppingWeekFromQuery(raw: string | null): string | null {
  if (!raw || !/^\d{4}-\d{2}-\d{2}$/.test(raw)) {
    return null;
  }
  try {
    return mondayOfISO(raw);
  } catch {
    return null;
  }
}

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

const TAB_VOICE_SCREEN: Record<FoodTab, FoodVoiceScreen> = {
  week: "week",
  recipes: "catalog",
  shopping: "shop",
  pantry: "home",
};

/**
 * «Покушать»: week plan, catalogue, «Дома» and «Купить», onboarding and
 * settings. The week tab is the home; a dish opens the full-screen recipe
 * view (`/food/recipe/…`); the gear opens the settings root
 * (`/food/settings/…`). The live stream of the current week feeds presence
 * and toasts; panels join the stream of the week they show.
 */
export default function FoodScreen() {
  const query = new URLSearchParams(typeof window === "undefined" ? "" : window.location.search);
  const initialTab = TAB_VALUES.find((value) => value === query.get("tab")) ?? "week";
  const initialShoppingWeek = shoppingWeekFromQuery(query.get("week"));
  const [tab, setTab] = useState<FoodTab>(initialTab);
  // Week the user selected in the week panel (or from a deep link): the week
  // panel, the voice FAB and the shopping recipe actions all follow it; the
  // list itself stays one per workspace.
  const [panelWeek, setPanelWeek] = useState<string | null>(initialShoppingWeek);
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

  function changeTab(next: FoodTab) {
    setTab(next);
    setQueryParam("tab", next === "week" ? null : next, true);
    window.scrollTo(0, 0);
  }

  // The shell voice FAB (spec 1.1/7): every food screen except settings —
  // cooking mode is a fixed overlay above the FAB layer, so it covers the
  // button while open. A recipe opened from a plan slot speaks for the
  // week, any other recipe for the catalogue.
  const voiceAvailable = useAnyVoiceAvailable();
  const voiceScreen: FoodVoiceScreen =
    recipeMatch !== null ? (recipeDay && recipeSlot ? "week" : "catalog") : TAB_VOICE_SCREEN[tab];
  const voiceWeek =
    recipeMatch !== null
      ? (recipeDay ? mondayOfISO(recipeDay) : week)
      : tab === "shopping"
        ? (panelWeek ?? initialShoppingWeek ?? week)
        : (panelWeek ?? week);

  // Every module registers its voice context; settings registers none, so
  // the shared voice button is hidden there.
  useRegisterVoiceFab(
    current && settingsMatch === null
      ? { workspaceId: current.id, screen: voiceScreen, week: voiceWeek, available: voiceAvailable }
      : null,
  );

  // The week tab has no inline add control: the FAB sends to the recipe
  // catalogue, where a dish can be opened and put into the plan.
  useFabAction(
    !showOnboarding && recipeMatch === null && settingsMatch === null && tab === "week"
      ? "Добавить блюдо в план"
      : null,
    () => changeTab("recipes"),
  );

  const chrome: FoodChromeValue = {
    tabs: (
      <div className="food-tabs">
        <Segmented label="Раздел" value={tab} options={TABS} onChange={changeTab} />
      </div>
    ),
    tools: (
      <>
        <PresenceBar members={presence} selfId={self?.id ?? null} />
        <button type="button" className="cv-iconbtn" aria-label="Настройки" onClick={() => navigate("/food/settings")}>
          <IconSettings />
        </button>
      </>
    ),
    top: current ? <ActiveTimers key={`timers-${current.id}`} workspaceId={current.id} /> : null,
  };

  return (
    <div className="page food-page">
      <SpaceState app="food" space={space} />

      {current && showOnboarding && prefs.data && (
        <Onboarding workspaceId={current.id} prefs={prefs.data} myPrefs={myPrefs.data ?? null} onDone={() => setTab("week")} />
      )}

      {current && !showOnboarding && recipeMatch !== null && (
        <RecipeView
          framed
          key={recipeMatch}
          workspaceId={current.id}
          recipeId={recipeMatch}
          entry={recipeEntry}
          onClose={closeSubpage}
        />
      )}

      {current && !showOnboarding && recipeMatch === null && settingsMatch !== null && (
        <SettingsPanel key={current.id} workspaceId={current.id} section={settingsSection} space={space} />
      )}

      {current && !showOnboarding && recipeMatch === null && settingsMatch === null && (
        <FoodChrome.Provider value={chrome}>
          {tab === "week" && (
            <WeekPanel key={current.id} workspaceId={current.id} initialWeek={panelWeek} onShownWeekChange={setPanelWeek} />
          )}
          {tab === "recipes" && <CatalogPanel key={current.id} workspaceId={current.id} />}
          {tab === "shopping" && (
            <FoodFrame>
              <ShoppingPanel
                key={current.id}
                workspaceId={current.id}
                initialWeek={panelWeek ?? undefined}
                week={panelWeek}
              />
            </FoodFrame>
          )}
          {tab === "pantry" && (
            <FoodFrame>
              <PantryPanel key={current.id} workspaceId={current.id} />
            </FoodFrame>
          )}
        </FoodChrome.Provider>
      )}

      {current && !showOnboarding && settingsMatch === null && <ReceiptFab workspaceId={current.id} />}
    </div>
  );
}
