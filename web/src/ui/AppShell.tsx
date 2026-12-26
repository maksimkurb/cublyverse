import { useEffect, type ComponentType, type ReactNode } from "react";

import { features } from "../features/registry";
import { Link } from "../router/router";
import { IconUser } from "./icons";
import { Kubi, type KubiApp } from "./kubi/Kubi";

import "./AppShell.css";
import "./kubi/tokens.css";

interface NavItem {
  route: string;
  title: string;
  icon: ComponentType<{ size?: number }>;
}

/** Sections of the app: every registered feature, then the profile. */
export const navItems: NavItem[] = [
  ...features.map((feature) => ({ route: feature.route, title: feature.title, icon: feature.icon })),
  { route: "/profile", title: "Профиль", icon: IconUser },
];

/** The route a bare `/app/` opens: the first feature. */
export const homeRoute = navItems[0].route;

/** The mini-app a route belongs to, used for the per-app accent tint. */
export function appOfRoute(route: string): KubiApp {
  if (route.startsWith("/food")) {
    return "food";
  }
  if (route.startsWith("/craft")) {
    return "craft";
  }
  if (route.startsWith("/profile") || route.startsWith("/tokens")) {
    return "profile";
  }
  return "reminders";
}

/**
 * Frame of every signed-in screen: the brand, the section navigation (a bottom
 * bar on a phone, a sidebar on a wide screen) and the screen itself. The shell
 * carries the accent of the open mini-app; the shared bottom bar (ui/fabs.tsx)
 * sits above the navigation.
 */
export function AppShell({ route, children }: { route: string; children: ReactNode }) {
  const current = route === "/" ? homeRoute : route;
  const app = appOfRoute(current);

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
          return (
            <Link
              key={item.route}
              to={item.route}
              className="cv-nav__item"
              aria-current={active ? "page" : undefined}
            >
              <span className="cv-nav__icon">
                <Icon size={16} />
              </span>
              {item.title}
            </Link>
          );
        })}
      </nav>

      <main className="cv-shell__main">{children}</main>
    </div>
  );
}
