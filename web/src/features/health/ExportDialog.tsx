import { useState, type FormEvent } from "react";

import type { HealthDiary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { IconDownload } from "../../ui/icons";
import { Button, Notice, Segmented, Sheet, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { useHealthMutations } from "./data";
import { localInput } from "./form";
import { browserTimezone } from "./format";

const day = (date: Date) => localInput(date).slice(0, 10);

/** The way to the file: large and at the top, so nobody has to look for it. */
export function ExportButton(props: { diary: HealthDiary; from: Date; to: Date }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className="health-export" onClick={() => setOpen(true)}>
        <IconDownload size={26} />
        <span>
          <strong>Скачать отчёт</strong>
          <small>Для печати и врача. Придёт вам в чат</small>
        </span>
      </button>
      {open && <ExportDialog {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

const hints = {
  pdf: "Готов к печати на A4: средние, графики и все замеры. ",
  xlsx: "Тот же отчёт таблицей: числа можно копировать и считать. ",
  json: "Только замеры, для программ. ",
};

/** Sends the readings of a period to the user's own chat as a file, also from a diary they only read. */
function ExportDialog({ diary, from, to, onClose }: { diary: HealthDiary; from: Date; to: Date; onClose: () => void }) {
  const host = useHost();
  const { send } = useHealthMutations();
  const [period, setPeriod] = useState({ from: day(from), to: day(to) });
  const [format, setFormat] = useState<"pdf" | "xlsx" | "json">("pdf");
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
    <Sheet
      title="Скачать отчёт"
      onClose={onClose}
      footer={
        <Button type="submit" form="health-export" variant="primary" big block loading={send.isPending}>
          Прислать в чат
        </Button>
      }
    >
      <form id="health-export" className="cv-form" onSubmit={submit} noValidate>
        <div className="health-dates">
          <TextField label="С" type="date" value={period.from} max={period.to} onChange={(event) => setPeriod({ ...period, from: event.target.value })} />
          <TextField label="По" type="date" value={period.to} min={period.from} onChange={(event) => setPeriod({ ...period, to: event.target.value })} />
        </div>
        <Segmented
          label="Формат"
          value={format}
          options={[
            { value: "pdf", label: "PDF" },
            { value: "xlsx", label: "Excel" },
            { value: "json", label: "JSON" },
          ]}
          onChange={setFormat}
        />
        <p className="health-hint">
          {hints[format]}
          {!diary.mine && `Дневник: ${diary.display_name}. `}Бот пришлёт файл вам туда же, куда напоминания: Telegram, Matrix или оба, как выбрано в профиле. Он останется в переписке, пока вы его не удалите.
        </p>
        {error && <Notice tone="error">{error}</Notice>}
      </form>
    </Sheet>
  );
}
