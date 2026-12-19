import { z } from "zod";
import { Catalog } from "@a2ui/web_core";
import { createComponentImplementation, useA2uiSurface, type ReactA2uiComponentProps } from "@a2ui/react";
import { Button } from "../../../ui/controls";
import { IconEdit } from "../../../ui/icons";

const TextApi = {
  name: "Text",
  schema: z.object({
    text: z.string(),
    variant: z.enum(["caption", "body"]).optional(),
    weight: z.number().optional(),
  }),
};

const ColumnApi = {
  name: "Column",
  schema: z.object({
    children: z.array(z.string()),
    justify: z.string().optional(),
    align: z.string().optional(),
    weight: z.number().optional(),
  }),
};

const RowApi = {
  name: "Row",
  schema: z.object({
    children: z.array(z.string()),
    justify: z.string().optional(),
    align: z.string().optional(),
    weight: z.number().optional(),
  }),
};

const CardApi = {
  name: "Card",
  schema: z.object({
    child: z.string(),
    weight: z.number().optional(),
  }),
};

const ButtonApi = {
  name: "Button",
  schema: z.object({
    child: z.string(),
    variant: z.string().optional(),
    action: z
      .object({
        event: z.object({
          name: z.string(),
          context: z.record(z.any()).optional(),
          userMessage: z.string().optional(),
        }),
      })
      .optional(),
    weight: z.number().optional(),
  }),
};

function TextComponent({ props }: ReactA2uiComponentProps<z.infer<typeof TextApi.schema>>) {
  const variant = props.variant ?? "body";
  return (
    <p className={`food-a2ui__text food-a2ui__text--${variant}`}>{props.text}</p>
  );
}

function ColumnComponent({ props, buildChild }: ReactA2uiComponentProps<z.infer<typeof ColumnApi.schema>>) {
  return (
    <div className="food-a2ui__column">
      {props.children.map((id: string) => buildChild(id))}
    </div>
  );
}

function RowComponent({ props, buildChild }: ReactA2uiComponentProps<z.infer<typeof RowApi.schema>>) {
  return (
    <div className="food-a2ui__row">
      {props.children.map((id: string) => buildChild(id))}
    </div>
  );
}

function CardComponent({ props, buildChild }: ReactA2uiComponentProps<z.infer<typeof CardApi.schema>>) {
  return (
    <article className="card food-a2ui__card">{buildChild(props.child)}</article>
  );
}

function ButtonComponent({ props, buildChild, context }: ReactA2uiComponentProps<z.infer<typeof ButtonApi.schema>>) {
  const surface = useA2uiSurface();
  const componentId = context.componentModel.id;

  const handleClick = async () => {
    if (surface && props.action) {
      await surface.dispatchAction(props.action, componentId);
    }
  };

  const variant = props.variant === "primary" ? "primary" : "outline";
  const isEdit = props.action?.event?.context?.action === "edit";
  const editLabel =
    typeof props.action?.event?.userMessage === "string" && props.action.event.userMessage !== ""
      ? props.action.event.userMessage
      : "Редактировать";

  return (
    <Button
      variant={variant}
      size="s"
      onClick={handleClick}
      className={isEdit ? "food-a2ui__button food-a2ui__button--icon" : "food-a2ui__button"}
      aria-label={isEdit ? editLabel : undefined}
      title={isEdit ? editLabel : undefined}
    >
      {isEdit ? <IconEdit size={16} aria-hidden="true" /> : buildChild(props.child)}
    </Button>
  );
}

export const foodCatalog = new Catalog(
  "https://cublyverse.maksimkurb.dev/catalog/food/v1",
  "1.0",
  [
    createComponentImplementation(TextApi, TextComponent as unknown as Parameters<typeof createComponentImplementation>[1]),
    createComponentImplementation(ColumnApi, ColumnComponent as unknown as Parameters<typeof createComponentImplementation>[1]),
    createComponentImplementation(RowApi, RowComponent as unknown as Parameters<typeof createComponentImplementation>[1]),
    createComponentImplementation(CardApi, CardComponent as unknown as Parameters<typeof createComponentImplementation>[1]),
    createComponentImplementation(ButtonApi, ButtonComponent as unknown as Parameters<typeof createComponentImplementation>[1]),
  ],
  []
);
