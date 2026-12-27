import { Fragment, useEffect, type ComponentType, type ReactNode } from "react";

import type { Me } from "../api/client";
import { useOptionalUser } from "../auth/AuthProvider";
import { homeRouteFor, visibleFeatures } from "../features/registry";
import type { FeatureTab } from "../features/types";
import { Link, useQueryParam } from "../router/router";
import { IconUser } from "./icons";
import { Kubi, type KubiApp } from "./kubi/Kubi";

import "./AppShell.css";
import "./kubi/tokens.css";

interface NavItem {
  route: string;
  title: string;
  icon: ComponentType<{ size?: number }>;
  tabs?: ReadonlyArray<FeatureTab>;
}

/** Sections of the app: the features the user has not hidden, then the profile. */
function navItemsFor(user: Me | null): NavItem[] {
  return [
    ...visibleFeatures(user).map((feature) => ({ route: feature.route, title: feature.title, icon: feature.icon, tabs: feature.tabs })),
    { route: "/profile", title: "Профиль", icon: IconUser },
  ];
}

/** The mini-app a route belongs to, used for the per-app accent tint. */
export function appOfRoute(route: string): KubiApp {
  if (route.startsWith("/food")) {
    return "food";
  }
  if (route.startsWith("/craft")) {
    return "craft";
  }
  if (route.startsWith("/health")) {
    return "health";
  }
  if (route.startsWith("/profile") || route.startsWith("/tokens")) {
    return "profile";
  }
  return "reminders";
}

/**
 * Frame of every signed-in screen: the brand, the section navigation (a bottom
 * bar on a phone, a sidebar with the tabs of the open section on a wide screen) and the screen itself. The shell
 * carries the accent of the open mini-app; the shared bottom bar (ui/fabs.tsx)
 * sits above the navigation.
 */
export function AppShell({ route, children }: { route: string; children: ReactNode }) {
  const user = useOptionalUser();
  const navItems = navItemsFor(user);
  const current = route === "/" ? homeRouteFor(user) : route;
  const app = appOfRoute(current);
  const queryTab = useQueryParam("tab");

  // Portals (sheets, menus) render next to #root, so the accent lives on the
  // document element as well to tint them too.
  useEffect(() => {
    document.documentElement.dataset.app = app;
    return () => {
      delete document.documentElement.dataset.app;
    };
  }, [app]);

  return (
    <div className="cv-shell" data-app={app}>
      <header className="cv-shell__brand">
        <Kubi app={app} mood="calm" fill={1} size={30} shadow={false} />
        <span className="cv-wordmark">cublyverse</span>
      </header>

      <nav className="cv-nav" aria-label="Разделы">
        {navItems.map((item) => {
          const Icon = item.icon;
          const active = item.route === current || current.startsWith(`${item.route}/`);
          // A nested screen (a recipe, settings) belongs to the section, not to a tab.
          const openTab = item.route === current ? (item.tabs?.find((tab) => tab.value === queryTab) ?? item.tabs?.[0]) : null;
          return (
            <Fragment key={item.route}>
              <Link to={item.route} className="cv-nav__item" aria-current={active ? (openTab ? "true" : "page") : undefined}>
                <span className="cv-nav__icon">
                  <Icon size={16} />
                </span>
                {item.title}
              </Link>
              {active && item.tabs && (
                <div className="cv-nav__tabs" role="group" aria-label={`${item.title}: вкладки`}>
                  {item.tabs.map((tab, index) => (
                    <Link
                      key={tab.value}
                      to={index === 0 ? item.route : `${item.route}?tab=${tab.value}`}
                      className="cv-nav__tab"
                      aria-current={tab === openTab ? "page" : undefined}
                    >
                      {tab.label}
                    </Link>
                  ))}
                </div>
              )}
            </Fragment>
          );
        })}
      </nav>

      <main className="cv-shell__main">{children}</main>
    </div>
  );
}
