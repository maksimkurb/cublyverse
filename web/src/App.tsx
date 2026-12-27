import { lazy, Suspense, useEffect, useMemo } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import { AuthProvider, useAuth, type AuthDeps } from "./auth/AuthProvider";
import { features, homeRouteFor } from "./features/registry";
import { HostContext } from "./host/HostContext";
import { host as defaultHost } from "./host/index";
import type { HostBridge } from "./host/types";
import ProfileScreen from "./profile/ProfileScreen";
import { useRoute } from "./router/router";
import { AppShell } from "./ui/AppShell";
import { Skeleton } from "./ui/controls";
import { FabProvider } from "./ui/fabs";
import { ToastHost } from "./ui/toasts";

/** Query client shared by every screen. */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        refetchOnWindowFocus: false,
        staleTime: 30_000,
      },
    },
  });
}

/** Props of the application root; tests inject fakes. */
export interface AppProps {
  host?: HostBridge;
  queryClient?: QueryClient;
  authDeps?: AuthDeps;
}

// Temporary F0-1 prototype page. The DEV constant is replaced at build time, so
// the dynamic import (and the page behind it) is dropped from production.
const CookLab = import.meta.env.DEV ? lazy(() => import("./lab/CookLab")) : null;

function RoutedScreen() {
  const route = useRoute();
  const homeRoute = homeRouteFor(useAuth().user);
  // `/assistant` is the deep link of the chat (PWA shortcut): it opens the
  // chat over the home screen; `?mode=chat` skips dictation.
  useEffect(() => {
    if (route === "/assistant") {
      const mode = new URLSearchParams(window.location.search).get("mode") === "chat" ? "chat" : "voice";
      window.history.replaceState(null, "", `/app${homeRoute}?assistant=${mode}`);
      window.dispatchEvent(new Event("cv:navigate"));
    }
  }, [route, homeRoute]);
  // The token screen moved into the profile; old links keep working.
  const current = route === "/" ? homeRoute : route === "/tokens" ? "/profile" : route;
  // Subpages (like /food/recipe/…) belong to their feature: prefix match keeps
  // the screen mounted while the URL deepens, so the browser back button and
  // the host back button walk back through them.
  const feature = features.find((item) => item.route === current || current.startsWith(`${item.route}/`)) ?? features[0];
  const Screen = current === "/profile" ? ProfileScreen : feature.component;

  return (
    <AppShell route={route === "/tokens" ? "/profile" : route}>
      <Suspense fallback={<Skeleton rows={4} />}>
        <Screen />
      </Suspense>
    </AppShell>
  );
}

/**
 * WebApp root: query cache, host bridge, auth gate and the routed shell. The
 * colour scheme is the `data-theme` attribute the host bridge keeps on
 * `<html>`.
 */
export default function App({ host = defaultHost, queryClient, authDeps }: AppProps) {
  const client = useMemo(() => queryClient ?? createQueryClient(), [queryClient]);
  const route = useRoute();

  // The prototype needs neither the host bridge nor a login, only the dev server.
  if (CookLab && route === "/lab/cook") {
    return (
      <Suspense fallback={null}>
        <CookLab />
      </Suspense>
    );
  }

  return (
    <QueryClientProvider client={client}>
      <HostContext.Provider value={host}>
        <div className="cv-root">
          <AuthProvider deps={authDeps}>
            <FabProvider>
              <RoutedScreen />
            </FabProvider>
            <ToastHost />
          </AuthProvider>
        </div>
      </HostContext.Provider>
    </QueryClientProvider>
  );
}
