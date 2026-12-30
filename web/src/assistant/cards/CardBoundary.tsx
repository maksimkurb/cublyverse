// One broken card must not take the page down: every card of the assistant is
// drawn inside this boundary.

import { Component, type ErrorInfo, type ReactNode } from "react";

import { reportClientError } from "../../api/errorReport";
import { UnreadableResult } from "./env";

import "./broken.css";

export interface CardBoundaryProps {
  children: ReactNode;
  /** What to show for a result the card cannot read (`UnreadableResult`). */
  unreadable?: ReactNode;
}

type State = { failure: "none" | "unreadable" | "crashed" };

export class CardBoundary extends Component<CardBoundaryProps, State> {
  state: State = { failure: "none" };

  static getDerivedStateFromError(error: unknown): State {
    return { failure: error instanceof UnreadableResult ? "unreadable" : "crashed" };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    if (!(error instanceof UnreadableResult)) {
      reportClientError(error, { kind: "render", componentStack: info.componentStack });
    }
  }

  render() {
    switch (this.state.failure) {
      case "unreadable":
        return this.props.unreadable ?? null;
      case "crashed":
        return (
          <p className="cv-card__broken" role="alert">
            Не получилось показать карточку.
          </p>
        );
      default:
        return this.props.children;
    }
  }
}
