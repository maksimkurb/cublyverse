import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// Global styles come first: component stylesheets imported by the app must win
// over the older layers at equal specificity.
import "./styles.css";
import "./ui/touch.css";
import "./ui/kubi/tokens.css";
import App from "./App";
import { host } from "./host";
import { CrashBoundary } from "./ui/CrashBoundary";
import { followThemeColor, registerAppShell } from "./pwa";

// The colour scheme (`data-theme`) must be on <html> before the first paint; the auth
// layer repeats the call after React mounts (Telegram's ready/expand).
host.init();
followThemeColor();

const container = document.getElementById("root");
if (!container) {
  throw new Error("root container is missing in index.html");
}

createRoot(container).render(
  <StrictMode>
    <CrashBoundary>
      <App />
    </CrashBoundary>
  </StrictMode>,
);

// Installable PWA and offline shell; failures (no support, dev scope) are
// silent and never block the app.
void registerAppShell();
