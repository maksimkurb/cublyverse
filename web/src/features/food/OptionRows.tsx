import { Checkbox, Switch } from "../../ui/controls";

/**
 * Rows of a checklist and of switches, built from the shared row. The box or
 * the switch is the control; the name is a second target for the finger, hidden
 * from the keyboard and screen readers, which would hear it twice.
 */

function RowName({ label, disabled, onPress }: { label: string; disabled?: boolean; onPress: () => void }) {
  return (
    <button type="button" className="kb-row__main" tabIndex={-1} aria-hidden="true" disabled={disabled} onClick={onPress}>
      <span className="kb-row__title kb-row__title--wrap">{label}</span>
    </button>
  );
}

export function CheckRow({ label, checked, disabled, onChange }: { label: string; checked: boolean; disabled?: boolean; onChange: (next: boolean) => void }) {
  return (
    <li className="kb-row">
      <span className="kb-row__lead">
        <Checkbox checked={checked} disabled={disabled} onCheckedChange={onChange} aria-label={label} />
      </span>
      <RowName label={label} disabled={disabled} onPress={() => onChange(!checked)} />
    </li>
  );
}

export function SwitchRow({ label, checked, onChange }: { label: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <li className="kb-row">
      <RowName label={label} onPress={() => onChange(!checked)} />
      <Switch checked={checked} onCheckedChange={onChange} aria-label={label} />
    </li>
  );
}
