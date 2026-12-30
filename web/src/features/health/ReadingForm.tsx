import { useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";

import type { HealthKind, HealthReading, HealthReadingInput } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Chips, Notice, Sheet, TextField } from "../../ui/controls";
import { useMedia, WIDE_QUERY } from "../../ui/media";
import { pushToast } from "../../ui/toasts";
import { useHealthMutations } from "./data";
import { emptyForm, formOf, isWholeValue, localInput, readingInput, type ReadingForm as Values } from "./form";
import { GLUCOSE_WHEN } from "./format";

/** Fields of a reading: the same for a new one and for a correction. */
export function ReadingForm({
  initial,
  submitLabel,
  autoFocus = false,
  onSubmit,
  onChange,
  frame,
}: {
  initial: Values;
  submitLabel: string;
  autoFocus?: boolean;
  /** Saves the reading; a rejection is shown and the values stay. */
  onSubmit: (input: HealthReadingInput) => Promise<void>;
  onChange?: () => void;
  /** Puts the button into the footer of a window instead of under the fields. */
  frame?: (form: ReactNode, button: ReactNode) => ReactNode;
}) {
  const id = useId();
  const host = useHost();
  const form = useRef<HTMLFormElement>(null);
  const [values, setValues] = useState(initial);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  function change(patch: Partial<Values>) {
    setValues((current) => ({ ...current, ...patch }));
    setError(null);
    onChange?.();
  }

  /** A typed value is whole: the next field gets the focus. */
  function type(name: "systolic" | "diastolic" | "pulse", value: string, next?: string) {
    change({ [name]: value });
    if (next && value.length > values[name].length && isWholeValue(value)) {
      form.current?.querySelector<HTMLInputElement>(`[name="${next}"]`)?.focus();
    }
  }

  /** Backspace in an empty field goes back to the previous one. */
  function goBack(event: KeyboardEvent<HTMLInputElement>, previous: string) {
    if (event.key === "Backspace" && event.currentTarget.value === "") {
      event.preventDefault();
      form.current?.querySelector<HTMLInputElement>(`[name="${previous}"]`)?.focus();
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    const result = readingInput(values);
    if ("error" in result) {
      setError(result.error);
      host.haptic("error");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSubmit(result.input);
    } catch (cause) {
      setError(describeApiError(cause));
      host.haptic("error");
    } finally {
      setBusy(false);
    }
  }

  // A zero cannot be taken for a value that is already typed, unlike a sample one.
  const number = { inputMode: "numeric", autoComplete: "off", maxLength: 3, placeholder: "0" } as const;
  const decimal = { inputMode: "decimal", autoComplete: "off", maxLength: 6, placeholder: "0" } as const;
  const button = (
    <Button type="submit" form={id} variant="primary" big block loading={busy}>
      {submitLabel}
    </Button>
  );
  const fields = (
    <form id={id} ref={form} className="health-form" onSubmit={submit} noValidate>
      {values.kind === "pressure" && (
        <div className="health-form__row">
          <TextField
            label="Верхнее"
            name="systolic"
            autoFocus={autoFocus}
            value={values.systolic}
            onChange={(event) => type("systolic", event.target.value, "diastolic")}
            {...number}
          />
          <TextField
            label="Нижнее"
            name="diastolic"
            value={values.diastolic}
            onChange={(event) => type("diastolic", event.target.value, "pulse")}
            onKeyDown={(event) => goBack(event, "systolic")}
            {...number}
          />
          <TextField
            label="Пульс"
            name="pulse"
            value={values.pulse}
            onChange={(event) => type("pulse", event.target.value)}
            onKeyDown={(event) => goBack(event, "diastolic")}
            {...number}
          />
        </div>
      )}
      {values.kind === "glucose" && (
        <>
          <TextField
            label="Сахар, ммоль/л"
            name="glucose"
            autoFocus={autoFocus}
            value={values.glucose}
            onChange={(event) => change({ glucose: event.target.value })}
            {...decimal}
          />
          <div className="cv-field">
            <span className="cv-field__label" aria-hidden="true">
              Когда измеряли
            </span>
            <Chips label="Когда измеряли" wrap value={values.when} options={GLUCOSE_WHEN} onChange={(when) => change({ when })} />
          </div>
        </>
      )}
      {values.kind === "weight" && (
        <TextField
          label="Вес, кг"
          name="weight"
          autoFocus={autoFocus}
          value={values.weight}
          onChange={(event) => change({ weight: event.target.value })}
          {...decimal}
        />
      )}
      {values.at === "" ? (
        <p className="health-now">
          <span>Время: сейчас</span>
          <button type="button" className="kb-link" onClick={() => change({ at: localInput(new Date()) })}>
            Изменить время
          </button>
        </p>
      ) : (
        <TextField
          label="Дата и время"
          type="datetime-local"
          max={localInput(new Date())}
          value={values.at}
          onChange={(event) => change({ at: event.target.value })}
        />
      )}
      <TextField
        label="Заметка"
        placeholder="Необязательно: самочувствие, лекарство"
        maxLength={200}
        value={values.note}
        onChange={(event) => change({ note: event.target.value })}
      />
      {error && <Notice tone="error">{error}</Notice>}
      {!frame && button}
    </form>
  );
  return frame ? frame(fields, button) : fields;
}

/** The entry of «Сегодня»: empties itself after a success and answers with the assessment. */
export function NewReading({ kind, onSaved }: { kind: HealthKind; onSaved: (reading: HealthReading | null) => void }) {
  const host = useHost();
  const wide = useMedia(WIDE_QUERY);
  const { create, remove } = useHealthMutations();
  const [round, setRound] = useState(0);
  // A repeated request after a lost answer must not store the reading twice.
  const clientId = useRef<string | null>(null);

  async function undo(id: string) {
    try {
      await remove.mutateAsync({ params: { path: { id } } });
      onSaved(null);
    } catch (cause) {
      await host.showAlert(`Не удалось отменить: ${describeApiError(cause)}`);
    }
  }

  return (
    <ReadingForm
      key={round}
      initial={emptyForm(kind)}
      submitLabel="Сохранить"
      autoFocus={wide}
      onChange={() => {
        clientId.current = null;
      }}
      onSubmit={async (input) => {
        clientId.current ??= crypto.randomUUID();
        const reading = await create.mutateAsync({ body: { ...input, client_id: clientId.current } });
        clientId.current = null;
        const alarming = ["raised", "high", "urgent"].includes(reading.assessment.level);
        host.haptic(alarming ? "warning" : "success");
        setRound((current) => current + 1);
        onSaved(reading);
        pushToast("Замер сохранён", { action: { label: "Отменить", onPress: () => void undo(reading.id) } });
      }}
    />
  );
}

/** Correction of a stored reading. */
export function EditReading({ reading, onClose }: { reading: HealthReading; onClose: () => void }) {
  const host = useHost();
  const { update } = useHealthMutations();
  return (
    <ReadingForm
      initial={formOf(reading)}
      submitLabel="Сохранить"
      onSubmit={async (input) => {
        await update.mutateAsync({ params: { path: { id: reading.id } }, body: input });
        host.haptic("success");
        onClose();
      }}
      frame={(form, button) => (
        <Sheet title="Изменить замер" swipeGuard="draft" onClose={onClose} footer={button}>
          {form}
        </Sheet>
      )}
    />
  );
}
