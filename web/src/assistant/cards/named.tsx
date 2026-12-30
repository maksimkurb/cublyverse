// Named components of the `present` tool: token-cheap cards for what has no
// ready tool card. The model sends the component name and compact data; the
// look is the same `AssistantCard` as everywhere. `$action` handling is the
// toolkit's own: a button or a tick dispatches `{ type: <action> }` into the
// action registry given to `createGenerativeToolkit`.

import { useState } from "react";
import { z } from "zod";
import type { GenerativeUILibrary } from "@assistant-ui/generative-ui/react";

import { Checkbox } from "../../ui/controls";
import { IconCheck, IconLayers } from "../../ui/icons";
import { CardBoundary } from "./CardBoundary";
import { AssistantCard, CardBody, CardPill, CardRow, CheckRow, type CardAction, type CardBlock } from "./AssistantCard";

const row = z.object({
  title: z.string().describe("Row text."),
  subtitle: z.string().optional().describe("Muted second line."),
  value: z.string().optional().describe("Right side, for example a quantity."),
  status: z.string().optional().describe("Short status pill, for example «есть»."),
});

const infoCardProps = z.object({
  title: z.string(),
  subtitle: z.string().optional(),
  rows: z.array(row).max(60),
  actions: z
    .array(z.object({ label: z.string().describe("Short button label."), action: z.string().describe("Action type.") }))
    .max(2)
    .optional(),
});

const checklistItem = row.omit({ status: true }).extend({ checked: z.boolean().optional() });

const checklistProps = z.object({
  title: z.string(),
  subtitle: z.string().optional(),
  items: z.array(checklistItem).max(60),
  action: z.string().optional().describe("Action type fired as a tick changes: {index, checked} arrives in the payload."),
});

type Dispatch = ((action: { type: string; [key: string]: unknown }) => unknown) | undefined;

function InfoCard({ title, subtitle, rows, actions, dispatch }: z.infer<typeof infoCardProps> & { dispatch: Dispatch }) {
  const blocks: CardBlock[] = rows.map((r, index) => ({
    key: `${index}:${r.title}`,
    row: (
      <CardRow
        title={r.title}
        subtitle={r.subtitle}
        qty={r.value}
        pill={r.status ? <CardPill>{r.status}</CardPill> : undefined}
      />
    ),
  }));
  const buttons: CardAction[] = (actions ?? []).map((a) => ({
    label: a.label,
    onClick: () => void dispatch?.({ type: a.action }),
  }));
  return (
    <AssistantCard state="info" icon={IconLayers} title={title} subtitle={subtitle} actions={buttons}>
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

function ChecklistRow({
  item,
  index,
  action,
  dispatch,
}: {
  item: z.infer<typeof checklistItem>;
  index: number;
  action?: string;
  dispatch: Dispatch;
}) {
  const [checked, setChecked] = useState(item.checked === true);
  return (
    <CheckRow
      done={checked}
      check={
        <Checkbox
          checked={checked}
          aria-label={item.title}
          onCheckedChange={(next) => {
            setChecked(next);
            if (action) {
              void dispatch?.({ type: action, index, checked: next, title: item.title });
            }
          }}
        />
      }
      title={item.title}
      subtitle={item.subtitle}
      qty={item.value}
    />
  );
}

function Checklist({ title, subtitle, items, action, dispatch }: z.infer<typeof checklistProps> & { dispatch: Dispatch }) {
  const blocks: CardBlock[] = items.map((item, index) => ({
    key: `${index}:${item.title}`,
    row: <ChecklistRow item={item} index={index} action={action} dispatch={dispatch} />,
  }));
  return (
    <AssistantCard state="info" icon={IconCheck} title={title} subtitle={subtitle}>
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

/** The named components the model may send through `present`. */
export const namedComponents: GenerativeUILibrary = {
  InfoCard: {
    description:
      "A card with a list: title, optional subtitle, rows [{title, subtitle?, value?, status?}] and up to two buttons actions [{label, action}]. Use it for an answer that has no ready card of its own; never for data a tool result card already shows.",
    properties: infoCardProps,
    render: (props) => (
      <CardBoundary>
        <InfoCard
          title={props.title}
          subtitle={props.subtitle}
          rows={props.rows}
          actions={props.actions}
          dispatch={props.$dispatch as Dispatch}
        />
      </CardBoundary>
    ),
  },
  Checklist: {
    description:
      "A card with ticks: title, optional subtitle, items [{title, subtitle?, value?, checked?}] and an optional action type fired when a tick changes.",
    properties: checklistProps,
    render: (props) => (
      <CardBoundary>
        <Checklist
          title={props.title}
          subtitle={props.subtitle}
          items={props.items}
          action={props.action}
          dispatch={props.$dispatch as Dispatch}
        />
      </CardBoundary>
    ),
  },
};
