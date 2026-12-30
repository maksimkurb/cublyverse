import { Component, useEffect, type ErrorInfo, type ReactNode } from "react";

import { reportClientError } from "../api/errorReport";

/** The crash screen defined by the inline script of `index.html`. */
interface CrashScreen {
  show: (error: unknown, details?: string) => void;
  started: () => void;
}

declare global {
  interface Window {
    cvCrash?: CrashScreen;
  }
}

/** Tells the inline script that React has drawn the page. */
function Started() {
  useEffect(() => {
    window.cvCrash?.started();
  }, []);
  return null;
}

/**
 * Outermost error boundary: a render error would otherwise unmount the whole
 * page and leave a blank window. The crash screen itself lives in `index.html`,
 * so it also covers a bundle that never loaded.
 */
export class CrashBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    reportClientError(error, { kind: "render", componentStack: info.componentStack });
    window.cvCrash?.show(error, info.componentStack ?? undefined);
  }

  render() {
    if (this.state.failed) {
      return null;
    }
    return (
      <>
        {this.props.children}
        <Started />
      </>
    );
  }
}
