import type { ComponentProps } from "react";

import { Sheet } from "../../ui/controls";

import "../../ui/rows.css";

/** Rights and dates of a token or of a connected application. */
export function AccessSheet({
  title,
  scopes,
  facts,
  onClose,
  remove,
}: {
  title: string;
  scopes: ReadonlyArray<string>;
  facts: ReadonlyArray<readonly [string, string]>;
  onClose: () => void;
  remove?: ComponentProps<typeof Sheet>["deleteAction"];
}) {
  return (
    <Sheet title={title} onClose={onClose} deleteAction={remove}>
      <ul className="kb-rows" aria-label="Сведения">
        {facts.map(([name, value]) => (
          <li className="kb-row" key={name}>
            <span className="kb-row__main">
              <span className="kb-row__title">{name}</span>
            </span>
            <span className="kb-row__value">{value}</span>
          </li>
        ))}
      </ul>
      <h3 className="kb-group">Области доступа</h3>
      <ul className="kb-rows" aria-label="Области доступа">
        {scopes.map((scope) => (
          <li className="kb-row" key={scope}>
            <span className="kb-row__main">
              <span className="kb-row__title">{scope}</span>
            </span>
          </li>
        ))}
      </ul>
    </Sheet>
  );
}
