import { TextField } from "../../ui/controls";

/**
 * Search box that sits next to the add field (`.food-addrow--find`): both take
 * half of the row, and the one that is not focused shrinks to an icon square.
 */
export function ListSearchField({
  label,
  placeholder,
  value,
  onChange,
}: {
  label: string;
  placeholder: string;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <div className="food-find__search">
      <TextField
        label={label}
        hideLabel
        type="search"
        placeholder={placeholder}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    </div>
  );
}
