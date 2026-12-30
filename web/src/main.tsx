import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// Global styles come first: component stylesheets imported by the app must win
// over the older layers at equal specificity.
import "./styles.css";
import "./ui/touch.css";
import "./ui/kubi/tokens.css";
import App from "./App";
import { installErrorReporting } from "./api/errorReport";
import { leaveLoginPages } from "./auth/loginHistory";
import { host } from "./host";
import { CrashBoundary } from "./ui/CrashBoundary";
import { followThemeColor, removeServiceWorker } from "./pwa";

// The colour scheme (`data-theme`) must be on <html> before the first paint; the auth
// layer repeats the call after React mounts (Telegram's ready/expand).
installErrorReporting();
host.init();
followThemeColor();

const container = document.getElementById("root");
if (!container) {
  throw new Error("root container is missing in index.html");
}

const root = createRoot(container);
const start = () =>
  root.render(
    <StrictMode>
      <CrashBoundary>
        <App />
      </CrashBoundary>
    </StrictMode>,
  );

if (leaveLoginPages()) {
  // The page is being replaced; should the browser refuse, the app opens here.
  setTimeout(start, 1500);
} else {
  start();
}

void removeServiceWorker();
