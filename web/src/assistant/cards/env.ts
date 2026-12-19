// What a card needs from the chat around it: the workspace the chat was
// opened in (the target of the card's buttons), and the shared props.

import { createContext, useCallback, useContext } from "react";

import { navigate } from "../../router/router";

import type { Rec } from "./shapes";

export interface CardEnv {
  workspaceId: string;
  /** Closes the chat sheet; a card that opens a screen calls it so the screen is not left under the sheet. */
  close?: () => void;
}

export const CardEnvContext = createContext<CardEnv>({ workspaceId: "" });

export function useCardEnv(): CardEnv {
  return useContext(CardEnvContext);
}

/** Props of every tool card: the call arguments and the parsed result. */
export interface ToolCardProps {
  toolName: string;
  args: Rec;
  data: Rec;
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** The space a tool call worked on: its `space` argument when that is an id, else the chat's workspace. */
export function spaceOf(args: Rec, env: CardEnv): string {
  const given = typeof args.space === "string" ? args.space.trim() : "";
  return UUID.test(given) ? given : env.workspaceId;
}

/** Thrown by a card when the result has the wrong shape: the chat then shows the text step. */
export class UnreadableResult extends Error {
  constructor() {
    super("tool result cannot be drawn as a card");
  }
}

/** Throws `UnreadableResult` unless `data[key]` is a list: an `{}` must not pass for an empty answer. */
export function needList(data: Rec, ...keys: string[]): void {
  if (!keys.some((key) => Array.isArray(data[key]))) {
    throw new UnreadableResult();
  }
}

/** Opens an app route from a card and closes the chat sheet over it. */
export function useCardNavigate(): (route: string) => void {
  const env = useCardEnv();
  const close = env.close;
  return useCallback(
    (route: string) => {
      navigate(route);
      close?.();
    },
    [close],
  );
}
