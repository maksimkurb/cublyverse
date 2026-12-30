import { useState } from "react";

import type { HealthReading } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Menu } from "../../ui/controls";
import { IconEdit, IconTrash } from "../../ui/icons";
import { pushToast } from "../../ui/toasts";
import { useHealthMutations } from "./data";
import { inputOf } from "./form";
import { readingDetails, readingValue, timeLabel } from "./format";
import { EditReading } from "./ReadingForm";

/** Rows of readings; the owner can correct and delete them. */
export function ReadingList({ readings, editable }: { readings: HealthReading[]; editable: boolean }) {
  const host = useHost();
  const { create, remove } = useHealthMutations();
  const [edited, setEdited] = useState<HealthReading | null>(null);

  async function restore(reading: HealthReading) {
    try {
      await create.mutateAsync({ body: { ...inputOf(reading), client_id: crypto.randomUUID() } });
    } catch (cause) {
      await host.showAlert(`Не удалось вернуть замер: ${describeApiError(cause)}`);
    }
  }

  async function discard(reading: HealthReading) {
    try {
      await remove.mutateAsync({ params: { path: { id: reading.id } } });
      pushToast("Замер удалён", { action: { label: "Вернуть", onPress: () => void restore(reading) } });
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить: ${describeApiError(cause)}`);
    }
  }

  return (
    <>
      <ul className="kb-rows health-readings">
        {readings.map((reading) => (
          <li className="kb-row" key={reading.id}>
            <time className="kb-row__lead kb-row__lead--time health-readings__time" dateTime={reading.measured_at}>
              {timeLabel(reading.measured_at)}
            </time>
            <span className="kb-row__main">
              <span className="kb-row__title kb-row__title--wrap">{readingValue(reading)}</span>
              {(reading.assessment.title || readingDetails(reading)) && (
                <span className="kb-row__sub kb-row__sub--wrap">
                  {reading.assessment.title && <Level reading={reading} />}
                  {reading.assessment.title && readingDetails(reading) && " · "}
                  {readingDetails(reading)}
                </span>
              )}
            </span>
            {editable && (
              <Menu
                label={`Действия с замером ${readingValue(reading)}, ${timeLabel(reading.measured_at)}`}
                items={[
                  { label: "Изменить", icon: <IconEdit />, onSelect: () => setEdited(reading) },
                  { label: "Удалить", icon: <IconTrash />, danger: true, onSelect: () => void discard(reading) },
                ]}
              />
            )}
          </li>
        ))}
      </ul>
      {edited && <EditReading reading={edited} onClose={() => setEdited(null)} />}
    </>
  );
}

/** The assessment in a word: never by the colour alone. */
export function Level({ reading }: { reading: HealthReading }) {
  return <span className={`health-level health-level--${reading.assessment.level}`}>{reading.assessment.title}</span>;
}
