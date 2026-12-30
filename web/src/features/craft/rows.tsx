import { useId, type ReactNode } from "react";

import type { CraftItem } from "../../api/client";
import { Checkbox } from "../../ui/controls";
import { Swatch } from "./Swatch";

/** What pressing the name of a row does. */
export interface RowAction {
  /** Accessible name, such as «Выбрать: …». */
  label: string;
  onClick: () => void;
  pressed?: boolean;
  busy?: boolean;
  disabled?: boolean;
}

/** One material as a row: the object, the name with one caption, a tail. */
export function ItemRow({
  item,
  lead,
  sub,
  action,
  tail,
  zoomable,
}: {
  item: CraftItem;
  /** Instead of the photo or colour of the item. */
  lead?: ReactNode;
  sub?: ReactNode;
  /** Without it the name is only shown. */
  action?: RowAction;
  /** The value or the one action at the right. */
  tail?: ReactNode;
  zoomable?: boolean;
}) {
  const id = useId();
  const described = [sub ? `${id}-sub` : "", tail ? `${id}-tail` : ""].filter(Boolean).join(" ");
  const text = (
    <>
      <span className="kb-row__title">{item.name}</span>
      {sub && (
        <span className="kb-row__sub" id={`${id}-sub`}>
          {sub}
        </span>
      )}
    </>
  );
  return (
    <li className="kb-row">
      <span className="kb-row__lead">{lead ?? <Swatch item={item} zoomable={zoomable} />}</span>
      {action ? (
        <button
          type="button"
          className="kb-row__main"
          aria-label={action.label}
          aria-describedby={described || undefined}
          aria-pressed={action.pressed}
          aria-busy={action.busy || undefined}
          disabled={action.busy || action.disabled}
          onClick={action.onClick}
        >
          {text}
        </button>
      ) : (
        <div className="kb-row__main">{text}</div>
      )}
      {tail && (
        <span className="kb-row__value" id={`${id}-tail`}>
          {tail}
        </span>
      )}
    </li>
  );
}

/** A yes / no line; place it inside `ul.kb-rows`. */
export function CheckRow({
  label,
  sub,
  checked,
  onCheckedChange,
}: {
  label: string;
  sub?: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <li className="kb-row">
      <span className="kb-row__lead">
        <Checkbox checked={checked} onCheckedChange={onCheckedChange} aria-label={sub ? `${label}, ${sub}` : label} />
      </span>
      <button type="button" className="kb-row__main" tabIndex={-1} aria-hidden="true" onClick={() => onCheckedChange(!checked)}>
        <span className="kb-row__title kb-row__title--wrap">{label}</span>
        {sub && <span className="kb-row__sub">{sub}</span>}
      </button>
    </li>
  );
}
