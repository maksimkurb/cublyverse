import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The shared components come first: a single class of a screen in styles.css may
// place or tint one of them. Component stylesheets imported by the app win over
// the older layers of styles.css at equal specificity.
import "./ui/buttons.css";
import "./ui/fields.css";
import "./ui/sheet.css";
import "./ui/states.css";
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
