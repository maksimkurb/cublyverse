import { useState, type FormEvent } from "react";

import type { HealthDiary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Notice, Segmented, Sheet, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { useHealthMutations } from "./data";
import { localInput } from "./form";
import { browserTimezone } from "./format";

const day = (date: Date) => localInput(date).slice(0, 10);

/** Sends the readings of a period to the user's own chat as a file, also from a diary they only read. */
export function ExportDialog({ diary, from, to, onClose }: { diary: HealthDiary; from: Date; to: Date; onClose: () => void }) {
  const host = useHost();
  const { send } = useHealthMutations();
  const [period, setPeriod] = useState({ from: day(from), to: day(to) });
  const [format, setFormat] = useState<"xlsx" | "json">("xlsx");
  const [error, setError] = useState<string | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!period.from || !period.to || period.from > period.to) {
      setError("Проверьте даты: начало должно быть не позже конца.");
      return;
    }
    setError(null);
    try {
      await send.mutateAsync({ body: { format, ...period, timezone: browserTimezone(), owner_id: diary.owner_id } });
      host.haptic("success");
      pushToast("Файл отправлен в чат");
      onClose();
    } catch (cause) {
      host.haptic("error");
      setError(describeApiError(cause));
    }
  }

  return (
    <Sheet title="Отправить файл в чат" onClose={onClose}>
      <form className="cv-form" onSubmit={submit} noValidate>
        <div className="health-dates">
          <TextField label="С" type="date" value={period.from} max={period.to} onChange={(event) => setPeriod({ ...period, from: event.target.value })} />
          <TextField label="По" type="date" value={period.to} min={period.from} onChange={(event) => setPeriod({ ...period, to: event.target.value })} />
        </div>
        <Segmented
          label="Формат"
          value={format}
          options={[
            { value: "xlsx", label: "Таблица XLSX" },
            { value: "json", label: "JSON" },
          ]}
          onChange={setFormat}
        />
        <p className="health-hint">
          {!diary.mine && `Дневник: ${diary.display_name}. `}Бот пришлёт файл вам туда же, куда напоминания: Telegram, Matrix или оба, как выбрано в профиле. Он останется в переписке, пока вы его не удалите.
        </p>
        {error && <Notice tone="error">{error}</Notice>}
        <Button type="submit" variant="primary" block loading={send.isPending}>
          Отправить
        </Button>
      </form>
    </Sheet>
  );
}
