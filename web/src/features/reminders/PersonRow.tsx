import { Checkbox } from "../../ui/controls";

/** A person to pick: the checkbox at the left, the whole row toggles it. */
export function PersonRow({
  name,
  note,
  avatarUrl,
  checked,
  onToggle,
}: {
  name: string;
  /** Tells apart people with one name: the e-mail. */
  note?: string;
  avatarUrl?: string;
  checked: boolean;
  onToggle: () => void;
}) {
  return (
    <li className="kb-row">
      <span className="kb-row__lead">
        <Checkbox checked={checked} onCheckedChange={onToggle} aria-label={name} />
      </span>
      <div className="kb-row__main kb-row__main--stretch" onClick={onToggle}>
        <span className="kb-row__title kb-row__title--wrap">{name}</span>
        {note && <span className="kb-row__sub kb-row__sub--wrap">{note}</span>}
      </div>
      {avatarUrl !== undefined && <img className="avatar" src={avatarUrl} alt="" loading="lazy" />}
    </li>
  );
}
