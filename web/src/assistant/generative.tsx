// Generative UI of the assistant: the model draws cards with the `present`
// tool out of assistant-ui's default vocabulary, and interactive nodes fire
// `$action`s that land in the registry below. This is the single place that
// turns model output into UI; proposals, stock answers and forms all use it.
// Next to assistant-ui's vocabulary it offers the named components `InfoCard`
// and `Checklist` (cards/named.tsx), which look like the ready tool cards.

import {
  JSONGenerativeUI,
  createActionRegistry,
  defaultGenerativeUILibrary,
  type ActionHandler,
} from "@assistant-ui/generative-ui/react";

import { namedComponents } from "./cards/named";

/** Handlers of the `$action` types the model (or the server) may emit. */
export type AssistantActions = Readonly<Record<string, ActionHandler>>;

/** Builds the `present` toolkit entry over the given action handlers. */
export function createGenerativeToolkit(handlers: AssistantActions = {}) {
  const generative = new JSONGenerativeUI({
    library: { ...defaultGenerativeUILibrary, ...namedComponents },
    actions: createActionRegistry(handlers),
  });
  // `present()` marks its schema as held by a "use generative" server build
  // and so never uploads it. Without that compiler the agent has no copy of
  // the schema, so the browser uploads it with every run.
  return { present: { ...generative.present(), unstable_backendDefault: undefined } };
}
