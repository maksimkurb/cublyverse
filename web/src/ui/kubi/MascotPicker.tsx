import { Kubi } from "./Kubi";
import { MASCOT_NAMES } from "./mascot";
import { MASCOTS, type KubiApp, type Mascot } from "./voxels";

import "./mascotPicker.css";

/** The shapes Kubi can take, one of them chosen. */
export function MascotPicker({
  value,
  onChange,
  app = "reminders",
  disabled = false,
}: {
  value: Mascot;
  onChange: (mascot: Mascot) => void;
  app?: KubiApp;
  disabled?: boolean;
}) {
  return (
    <div className="kb-mascots" role="radiogroup" aria-label="Как выглядит Куби">
      {MASCOTS.map((mascot) => (
        <label className="kb-mascot" key={mascot}>
          <input
            type="radio"
            name="mascot"
            className="cv-sr-only"
            value={mascot}
            checked={mascot === value}
            disabled={disabled}
            onChange={() => onChange(mascot)}
          />
          <Kubi still mascot={mascot} app={app} mood="calm" fill={1} size={72} shadow={false} />
          <span>{MASCOT_NAMES[mascot]}</span>
        </label>
      ))}
    </div>
  );
}
