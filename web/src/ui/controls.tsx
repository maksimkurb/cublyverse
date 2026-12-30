import { useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type HTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type Ref,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes, type CSSProperties, } from "react";
import { createPortal } from "react-dom";
import { Checkbox as BaseCheckbox } from "@base-ui/react/checkbox";
import { Dialog } from "@base-ui/react/dialog";
import { Switch as BaseSwitch } from "@base-ui/react/switch";

import { useHostBackButton, useVerticalSwipeLock } from "../host/HostContext";
import { IconCheck, IconClose, IconPlus, IconSearch } from "./icons";
import { useSheetSwipe, type SheetSwipeGuard } from "./sheetSwipe";

/**
 * The Cublyverse UI kit: Base UI primitives for behaviour (dialog, switch,
 * checkbox) and native elements for everything else, styled by `styles.css`.
 */

function cx(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(" ");
}

export type ButtonVariant =
  | "primary"
  | "outline"
  | "danger"
  /** @deprecated dark fill; use `primary`, or `Chips` for a choice. */
  | "solid"
  /** @deprecated no border; use `outline` or `.kb-link`. */
  | "ghost";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  /** `primary` is the one filled action of a screen or a dialog. */
  variant?: ButtonVariant;
  /** 52px and 17px instead of 44px and 15px: the main action. */
  big?: boolean;
  /** @deprecated `s` only narrows the side padding. */
  size?: "m" | "s";
  /** Stretches to the container width. */
  block?: boolean;
  /** Disables the button and marks it busy. */
  loading?: boolean;
}

export function Button({
  variant = "outline",
  big,
  size = "m",
  block,
  loading,
  className,
  disabled,
  type = "button",
  children,
  ...rest
}: ButtonProps) {
  return (
    <button
      type={type}
      className={cx("cv-btn", `cv-btn--${variant}`, big && "cv-btn--big", size === "s" && "cv-btn--s", block && "cv-btn--block", className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      {...rest}
    >
      {loading && <span className="cv-btn__spinner" aria-hidden="true" />}
      {children}
    </button>
  );
}

/**
 * «Add something» above the list it fills. It looks the same on every screen
 * and always says what it adds; there is no bare «+» anywhere.
 */
export function AddButton({ className, children, ...rest }: ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button type="button" className={cx("cv-add", className)} {...rest}>
      <IconPlus size={20} aria-hidden="true" />
      <span>{children}</span>
    </button>
  );
}

function FieldShell({ id, label, hint, hideLabel, children }: { id: string; label: string; hint?: string; hideLabel?: boolean; children: ReactNode }) {
  return (
    <div className="cv-field">
      <label className={hideLabel ? "cv-sr-only" : "cv-field__label"} htmlFor={id}>
        {label}
      </label>
      {children}
      {hint && <p className="cv-field__hint">{hint}</p>}
    </div>
  );
}

interface FieldProps {
  label: string;
  hint?: string;
  /** Monospace digits: times, numbers, tokens. */
  mono?: boolean;
}

export function TextField({ label, hint, mono, className, hideLabel, id: idProp, ...rest }: FieldProps & InputHTMLAttributes<HTMLInputElement> & { hideLabel?: boolean }) {
  const generatedId = useId();
  const id = idProp ?? generatedId;
  return (
    <FieldShell id={id} label={label} hint={hint} hideLabel={hideLabel}>
      <input id={id} className={cx("cv-input", mono && "cv-input--mono", className)} {...rest} />
    </FieldShell>
  );
}

export function TextAreaField({
  label,
  hint,
  className,
  ...rest
}: FieldProps & TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const id = useId();
  return (
    <FieldShell id={id} label={label} hint={hint}>
      <textarea id={id} className={cx("cv-input cv-input--area", className)} {...rest} />
    </FieldShell>
  );
}

export function SelectField({
  label,
  hint,
  className,
  children,
  hideLabel,
  ...rest
}: FieldProps & SelectHTMLAttributes<HTMLSelectElement> & { hideLabel?: boolean }) {
  const id = useId();
  return (
    <FieldShell id={id} label={label} hint={hint} hideLabel={hideLabel}>
      <select id={id} className={cx("cv-input cv-input--select", className)} {...rest}>
        {children}
      </select>
    </FieldShell>
  );
}

export interface SwitchProps {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  disabled?: boolean;
  "aria-label": string;
}

export function Switch({ checked, onCheckedChange, disabled, ...rest }: SwitchProps) {
  return (
    <BaseSwitch.Root
      className="cv-switch"
      checked={checked}
      disabled={disabled}
      onCheckedChange={(next) => onCheckedChange(next)}
      {...rest}
    >
      <BaseSwitch.Thumb className="cv-switch__thumb" />
    </BaseSwitch.Root>
  );
}

export interface CheckboxProps {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  disabled?: boolean;
  /** Accessible name; the box itself carries no text. */
  "aria-label"?: string;
}

export function Checkbox({ checked, onCheckedChange, disabled, ...rest }: CheckboxProps) {
  return (
    <BaseCheckbox.Root className="cv-check" checked={checked} disabled={disabled} onCheckedChange={(next) => onCheckedChange(next)} {...rest}>
      <BaseCheckbox.Indicator className="cv-check__mark">
        <IconCheck size={14} />
      </BaseCheckbox.Indicator>
    </BaseCheckbox.Root>
  );
}

/** A choice between a few options, shown as one segmented bar. */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: ReadonlyArray<{ value: T; label: string }>;
  onChange: (value: T) => void;
}) {
  return (
    <div className="cv-segmented" role="group" aria-label={label}>
      {options.map((option) => (
        <button
          type="button"
          key={option.value}
          className="cv-segmented__item"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

/**
 * «Find» above a list: the field, a clear button once there is text, and
 * whatever the screen puts beside it (a «⋯» menu, a colour button).
 */
export function SearchField({
  label,
  value,
  onChange,
  placeholder,
  inputRef,
  autoFocus,
  maxLength,
  className,
  children,
}: {
  /** Accessible name, such as «Поиск в каталоге». */
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** Defaults to `label` with an ellipsis. */
  placeholder?: string;
  inputRef?: Ref<HTMLInputElement>;
  autoFocus?: boolean;
  maxLength?: number;
  className?: string;
  /** Actions beside the field. */
  children?: ReactNode;
}) {
  const own = useRef<HTMLInputElement | null>(null);
  const attach = useCallback(
    (node: HTMLInputElement | null) => {
      own.current = node;
      if (typeof inputRef === "function") {
        inputRef(node);
      } else if (inputRef) {
        (inputRef as { current: HTMLInputElement | null }).current = node;
      }
    },
    [inputRef],
  );
  return (
    <div className={cx("cv-search", className)}>
      <div className="cv-search__box" onClick={() => own.current?.focus()}>
        <IconSearch size={20} />
        <input
          ref={attach}
          type="search"
          enterKeyHint="search"
          className="cv-search__input"
          aria-label={label}
          placeholder={placeholder ?? `${label}…`}
          autoFocus={autoFocus}
          maxLength={maxLength}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
        {value !== "" && (
          <button
            type="button"
            className="cv-search__clear"
            aria-label="Очистить поиск"
            onClick={() => {
              onChange("");
              own.current?.focus();
            }}
          >
            <IconClose size={18} />
          </button>
        )}
      </div>
      {children}
    </div>
  );
}

export interface ChipOption<T extends string | number> {
  value: T;
  label: ReactNode;
  /** Accessible name when the visible label is short («Пн» — «Понедельник»). */
  ariaLabel?: string;
  disabled?: boolean;
}

export type ChipsProps<T extends string | number> = {
  /** Accessible name of the group. */
  label: string;
  options: ReadonlyArray<ChipOption<T>>;
  disabled?: boolean;
  /** Breaks into lines instead of scrolling sideways. */
  wrap?: boolean;
  /** Equal columns: days of the week, steps of a quantity. */
  columns?: number;
  className?: string;
} & (
  | {
      multiple?: false;
      /** The chosen one, `null` for none; leave out for plain quick picks. */
      value?: T | null;
      /** Also called for the chosen chip: the screen decides whether it clears. */
      onChange: (value: T) => void;
    }
  | { multiple: true; value: ReadonlyArray<T>; onChange: (value: T[]) => void }
);

/** A filter or a quick pick among many values. */
export function Chips<T extends string | number>(props: ChipsProps<T>) {
  const { label, options, disabled, wrap, columns, className } = props;
  const pressed = (value: T) => {
    if (props.multiple) {
      return props.value.includes(value);
    }
    return props.value === undefined ? undefined : props.value === value;
  };
  const pick = (value: T) => {
    if (!props.multiple) {
      props.onChange(value);
      return;
    }
    // The order of the options, so a week stays a week.
    const next = options.map((option) => option.value).filter((each) => (each === value ? !props.value.includes(each) : props.value.includes(each)));
    props.onChange(next);
  };
  return (
    <div
      className={cx("kb-chips", wrap && "kb-chips--wrap", columns !== undefined && "kb-chips--grid", className)}
      style={columns === undefined ? undefined : ({ "--kb-chips-columns": columns } as CSSProperties)}
      role="group"
      aria-label={label}
    >
      {options.map((option) => (
        <button
          type="button"
          key={option.value}
          className="kb-chip"
          aria-label={option.ariaLabel}
          aria-pressed={pressed(option.value)}
          disabled={disabled || option.disabled}
          onClick={() => pick(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

/** A unit of the field: a food unit code, or a code with its own short name. */
export type StepperUnit = string | { value: string; label: string };

const UNIT_SHORT: Record<string, string> = { g: "г", kg: "кг", ml: "мл", l: "л", pcs: "шт" };
const UNIT_STEP: Record<string, number> = { g: 50, ml: 50, kg: 0.1, l: 0.1 };
/** Size of a unit in kilograms or litres: a shopping list takes a litre for a kilogram. */
const UNIT_SIZE: Record<string, number> = { g: 0.001, kg: 1, ml: 0.001, l: 1 };

const quantity = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 6, useGrouping: false });

/** A typed quantity, with a comma or a dot; NaN when it is not a number. */
function parseQuantity(text: string): number {
  const plain = text.trim().replace(",", ".");
  return plain === "" ? NaN : Number(plain);
}

/** The number in another unit; the text as it was when it is not a number. */
function convertQuantity(text: string, from: string, to: string): string {
  const source = UNIT_SIZE[from];
  const target = UNIT_SIZE[to];
  const number = parseQuantity(text);
  if (!Number.isFinite(number) || source === undefined || from === to) {
    return text;
  }
  // «200 г» has no piece count: at least one, never «0,2 шт».
  const converted = target === undefined ? Math.max(number > 0 ? 1 : 0, Math.round(number * source)) : (number * source) / target;
  return quantity.format(converted);
}

type StepperProps = {
  label: string;
  hideLabel?: boolean;
  /** Shown as it is: «2», «3 порции». */
  value: string | number;
  disabled?: boolean;
  decrementDisabled?: boolean;
  incrementDisabled?: boolean;
  /** Defaults to «Меньше: {label}». */
  decrementLabel?: string;
  /** Defaults to «Больше: {label}». */
  incrementLabel?: string;
  /** 52px buttons: wet hands, a kitchen. */
  big?: boolean;
  inputMode?: "decimal" | "numeric";
  placeholder?: string;
} & (
  | {
      /** The screen counts the step itself. */
      onStep: (direction: -1 | 1) => void;
      onChange?: (value: string) => void;
      unit?: never;
      units?: never;
      onUnitChange?: never;
      step?: never;
    }
  | {
      unit: string;
      /** In the order a press goes through them, the product's own first. */
      units: ReadonlyArray<StepperUnit>;
      /** The next unit, and the value already converted to it. */
      onUnitChange: (unit: string, value: string) => void;
      onChange: (value: string) => void;
      /** Instead of 50 for g and ml, 0.1 for kg and l, 1 for the rest. */
      step?: number;
      onStep?: never;
    }
);

/**
 * A number with − and + beside it. The screen owns the step: `onStep` gets the
 * direction. With `onChange` the value is also typed, without it it is only
 * shown.
 *
 * With `unit` the field is a quantity: the unit is a button inside it, and
 * the component steps and converts the number itself.
 */
export function Stepper({
  label,
  hideLabel,
  value,
  onStep,
  onChange,
  unit,
  units,
  onUnitChange,
  step,
  disabled,
  decrementDisabled,
  incrementDisabled,
  decrementLabel,
  incrementLabel,
  big,
  inputMode = "decimal",
  placeholder,
}: StepperProps) {
  const id = useId();
  const labelId = `${id}-label`;
  const labelClass = hideLabel ? "cv-sr-only" : "cv-field__label";
  const [announced, setAnnounced] = useState("");
  // The amount the person entered. Every unit is counted from it, so a full
  // round through «шт» comes back to the same number.
  const entered = useRef({ value: "", unit: "", shownValue: "", shownUnit: "" });

  const choices = (units ?? []).map((item) =>
    typeof item === "string" ? { value: item, label: UNIT_SHORT[item] ?? item } : item,
  );
  const position = choices.findIndex((item) => item.value === unit);
  const shown = choices[position]?.label ?? UNIT_SHORT[unit ?? ""] ?? unit;
  const next = choices.length > 0 ? choices[(position + 1) % choices.length] : undefined;
  const number = parseQuantity(String(value));

  function press(direction: -1 | 1) {
    if (onStep) {
      onStep(direction);
      return;
    }
    const size = step ?? UNIT_STEP[unit ?? ""] ?? 1;
    const from = Number.isFinite(number) ? number : 0;
    onChange?.(quantity.format(Math.max(0, from + direction * size)));
  }

  const input = onChange && (
    <input
      id={id}
      className="cv-input cv-input--mono cv-stepper__value"
      inputMode={inputMode}
      placeholder={placeholder}
      disabled={disabled}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  );

  return (
    <div className="cv-field">
      {onChange ? (
        <label className={labelClass} htmlFor={id}>
          {label}
        </label>
      ) : (
        <span className={labelClass} id={labelId}>
          {label}
        </span>
      )}
      <div className={cx("cv-stepper", big && "cv-stepper--big")}>
        <button
          type="button"
          className="cv-stepper__btn"
          aria-label={decrementLabel ?? `Меньше: ${label}`}
          disabled={disabled || decrementDisabled || (unit !== undefined && !(number > 0))}
          onClick={() => press(-1)}
        >
          −
        </button>
        {unit !== undefined ? (
          <div className="cv-stepper__field">
            {input}
            {next && next.value !== unit ? (
              <button
                type="button"
                className="cv-stepper__unit"
                aria-label={`Единица: ${shown}. Нажмите, чтобы сменить`}
                disabled={disabled}
                onClick={() => {
                  setAnnounced(`Единица: ${next.label}`);
                  const last = entered.current;
                  const kept = last.shownValue === String(value) && last.shownUnit === unit;
                  const from = kept ? { value: last.value, unit: last.unit } : { value: String(value), unit };
                  const converted = convertQuantity(from.value, from.unit, next.value);
                  entered.current = { ...from, shownValue: converted, shownUnit: next.value };
                  onUnitChange?.(next.value, converted);
                }}
              >
                <span>{shown}</span>
              </button>
            ) : (
              <span className="cv-stepper__unit">
                <span>{shown}</span>
              </span>
            )}
          </div>
        ) : (
          (input ?? (
            <output className="cv-stepper__value" aria-labelledby={labelId}>
              {value}
            </output>
          ))
        )}
        <button
          type="button"
          className="cv-stepper__btn"
          aria-label={incrementLabel ?? `Больше: ${label}`}
          disabled={disabled || incrementDisabled}
          onClick={() => press(1)}
        >
          +
        </button>
      </div>
      {unit !== undefined && (
        <span className="cv-sr-only" aria-live="polite">
          {announced}
        </span>
      )}
    </div>
  );
}

export type BadgeTone = "neutral" | "accent" | "ok" | "warn" | "danger";

/** A short state, in a word: never said by the colour alone. */
export function Badge({ tone = "neutral", className, children, ...rest }: HTMLAttributes<HTMLSpanElement> & { tone?: BadgeTone }) {
  return (
    <span className={cx("badge", tone !== "neutral" && `badge--${tone}`, className)} {...rest}>
      {children}
    </span>
  );
}

export interface MenuItem {
  label: string;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
  /** Toggle state, shown as a checkmark. */
  checked?: boolean;
  /** Decorative leading icon of the menu item. */
  icon?: ReactNode;
}

/** Anchor (wrapper/button) rectangle in viewport coordinates. */
export interface MenuAnchorRect {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

/** Viewport size in CSS pixels. */
export interface MenuViewportSize {
  width: number;
  height: number;
}

/** Estimated size of the open menu list in CSS pixels. */
export interface MenuListSize {
  width: number;
  height: number;
}

export interface MenuPlacement {
  /** Open above the anchor (`bottom: 100% + 4px`) instead of below it. */
  flipUp: boolean;
  /** Viewport x of the list's left edge, clamped 12px from both edges. */
  left: number;
  /** Explicit list width in px: every item spans this full width. */
  width: number;
  /** List max-width in px: at most the viewport minus the 12px margins. */
  maxWidth: number;
}

/**
 * Pure placement decision for {@link Menu}: flip up when the space below
 * cannot fit the list (and there is more room above), and clamp the list
 * horizontally so it stays inside the viewport with 12px margins. The
 * default alignment keeps the list's right edge at the anchor's right edge,
 * so menus at the right screen edge are unaffected unless they would spill.
 */
export function computeMenuPlacement(
  anchor: MenuAnchorRect,
  viewport: MenuViewportSize,
  menu: MenuListSize,
): MenuPlacement {
  const margin = 12;
  const maxWidth = Math.max(0, Math.min(menu.width, viewport.width - margin * 2));
  const rightLimit = Math.max(margin, viewport.width - margin - maxWidth);
  const left = Math.min(Math.max(anchor.right - maxWidth, margin), rightLimit);
  const spaceBelow = viewport.height - anchor.bottom;
  const spaceAbove = anchor.top;
  const neededBelow = menu.height + 4 + margin;
  const flipUp = spaceBelow < neededBelow && spaceAbove > spaceBelow;
  return { flipUp, left, width: maxWidth, maxWidth };
}

/**
 * Rough list size before render: a width from the longest label and a
 * height of 56px per row plus slack — rendered rows grow past their 44px
 * minimum with the inherited line-height, and underestimating the height
 * would keep a bottom-anchored menu from flipping up.
 */
function estimateMenuListSize(items: MenuItem[]): MenuListSize {
  const hasCheck = items.some((item) => item.checked !== undefined);
  const hasIcon = items.some((item) => item.icon !== undefined);
  const longest = items.reduce((max, item) => Math.max(max, item.label.length), 0);
  return {
    width: Math.max(260, longest * 8 + 40 + (hasCheck ? 20 : 0) + (hasIcon ? 28 : 0)),
    height: items.length * 56 + 8,
  };
}

/**
 * Compact «⋯/Действия» menu (WebApp rework): secondary actions of a tile live
 * in one menu instead of a row of buttons. Escape, an outside tap, or the
 * host back button closes it. On open the list is placed inside the viewport
 * (see {@link computeMenuPlacement}): it flips up near the bottom edge and
 * is clamped horizontally near the side edges. The list renders next to the
 * app, above every bar and scroll container of the screen; inside a dialog it
 * stays in place, because a dialog makes everything outside it inert.
 */
interface OpenMenuPlacement extends MenuPlacement {
  anchor: DOMRect;
  layer: HTMLElement | null;
}

function menuListStyle(placement: OpenMenuPlacement): CSSProperties {
  const { anchor, flipUp, left, width, maxWidth } = placement;
  // The non-flipped edge must be reset to auto explicitly: the stylesheet's
  // top would otherwise stretch the list between the two edges. The explicit
  // width keeps the list and every full-width item from shrinking or clipping.
  if (placement.layer) {
    return {
      position: "fixed",
      top: flipUp ? "auto" : anchor.bottom + 4,
      bottom: flipUp ? window.innerHeight - anchor.top + 4 : "auto",
      left,
      right: "auto",
      width,
      maxWidth,
    };
  }
  return {
    top: flipUp ? "auto" : "calc(100% + 4px)",
    bottom: flipUp ? "calc(100% + 4px)" : "auto",
    left: left - anchor.left,
    right: "auto",
    width,
    maxWidth,
  };
}

export function Menu({
  label,
  items,
  triggerClassName,
  active = false,
}: {
  label: string;
  items: MenuItem[];
  /** Extra class on the trigger button (e.g. a round FAB-sized variant). */
  triggerClassName?: string;
  /** A filter-like toggle is on: the trigger carries a red dot. */
  active?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [placement, setPlacement] = useState<OpenMenuPlacement | null>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const buttonId = useId();

  function toggle() {
    if (!open && boxRef.current) {
      const rect = boxRef.current.getBoundingClientRect();
      const computed = computeMenuPlacement(
        { top: rect.top, bottom: rect.bottom, left: rect.left, right: rect.right },
        { width: window.innerWidth, height: window.innerHeight },
        estimateMenuListSize(items),
      );
      setPlacement({ ...computed, anchor: rect, layer: boxRef.current.closest(".cv-sheet") ? null : document.body });
    }
    setOpen((value) => !value);
  }

  useEffect(() => {
    if (!open) {
      return;
    }
    const enabledItems = () =>
      Array.from(listRef.current?.querySelectorAll<HTMLButtonElement>(".cv-menu__item:not(:disabled)") ?? []);
    enabledItems()[0]?.focus();

    function onPointer(event: PointerEvent) {
      const target = event.target as Node;
      if (!boxRef.current?.contains(target) && !listRef.current?.contains(target)) {
        setOpen(false);
      }
    }
    // The list does not move with the page: scrolling closes it.
    const onScroll = () => setOpen(false);
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") {
        setOpen(false);
        triggerRef.current?.focus();
        return;
      }
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp" && event.key !== "Home" && event.key !== "End") {
        return;
      }
      const items = enabledItems();
      if (items.length === 0) {
        return;
      }
      event.preventDefault();
      const index = items.indexOf(document.activeElement as HTMLButtonElement);
      const next =
        event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : event.key === "ArrowDown" ? (index + 1) % items.length : (index - 1 + items.length) % items.length;
      items[next]?.focus();
    }
    window.addEventListener("pointerdown", onPointer);
    window.addEventListener("keydown", onKey);
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("pointerdown", onPointer);
      window.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const list = open && (
    <>
      {/* Transparent backdrop above floating buttons: an outside tap closes. */}
      <span
        className="cv-menu__backdrop"
        aria-hidden="true"
        data-no-sheet-swipe=""
        onPointerDown={() => setOpen(false)}
      />
    <ul
      ref={listRef}
      className="cv-menu__list"
      role="menu"
      aria-labelledby={buttonId}
      data-flip={placement?.flipUp ? "up" : undefined}
      style={placement ? menuListStyle(placement) : undefined}
    >
      {items.map((item) => (
        <li key={item.label} role="none">
          <button
            type="button"
            role={item.checked === undefined ? "menuitem" : "menuitemcheckbox"}
            aria-checked={item.checked === undefined ? undefined : item.checked}
            className="cv-menu__item"
            data-danger={item.danger || undefined}
            disabled={item.disabled}
            onClick={() => {
              setOpen(false);
              triggerRef.current?.focus();
              item.onSelect();
            }}
          >
            {item.icon !== undefined && (
              <span className="cv-menu__icon" aria-hidden="true">
                {item.icon}
              </span>
            )}
            <span className="cv-menu__label">
              {item.checked ? (
                <span className="cv-menu__check" aria-hidden="true">
                  ✓
                </span>
              ) : null}
              <span className="cv-menu__text">{item.label}</span>
            </span>
          </button>
        </li>
      ))}
    </ul>
    </>
  );

  return (
    <div className="cv-menu" ref={boxRef}>
      <button
        type="button"
        ref={triggerRef}
        id={buttonId}
        className={cx("cv-iconbtn", "cv-menu__trigger", triggerClassName)}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={label}
        data-active={active || undefined}
        onClick={toggle}
      >
        <span aria-hidden="true">⋯</span>
        {active && <span className="cv-menu__dot" aria-hidden="true" data-testid="menu-active-dot" />}
      </button>
      {placement?.layer ? createPortal(list, placement.layer) : list}
    </div>
  );
}

/** An inline message: `error` announces itself to assistive technology. */
export function Notice({
  tone = "info",
  title,
  children,
}: {
  tone?: "info" | "error";
  title?: string;
  children: ReactNode;
}) {
  return (
    <div className={cx("cv-notice", tone === "error" && "cv-notice--error")} role={tone === "error" ? "alert" : undefined}>
      {title && <strong className="cv-notice__title">{title}</strong>}
      <span>{children}</span>
    </div>
  );
}

/** Loading placeholder echoing real rows/cards; announced once, sr-only. */
export function Skeleton({ rows = 3, card = false }: { rows?: number; card?: boolean }) {
  return (
    <div className="cv-skel-list" aria-busy="true">
      <span className="cv-sr-only" role="status">
        Загрузка…
      </span>
      {Array.from({ length: rows }, (_, index) => (
        <span key={index} className={card ? "cv-skel cv-skel--card" : "cv-skel cv-skel--row"} aria-hidden="true" />
      ))}
    </div>
  );
}

/** What a list shows when it has nothing to show. */
export function EmptyState({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="cv-empty">
      <p className="cv-empty__title">{title}</p>
      {children && <p className="cv-empty__text">{children}</p>}
    </div>
  );
}

export interface SheetDeleteAction {
  label: string;
  onClick: () => void;
  disabled?: boolean;
  /** Disables the link and marks it busy. */
  loading?: boolean;
}

/**
 * Modal sheet: slides from the bottom on a phone, sits in the centre on a wide
 * screen. Base UI owns focus trapping, Escape and the backdrop. The host back
 * button closes it, and on a phone it can be dragged down: by the title row,
 * or by the content as far as `swipeGuard` allows.
 *
 * `footer` stays at the bottom while the body scrolls: the main button. It is
 * outside any form of the body, so submit a form with `form="its-id"`.
 * `deleteAction` is the red link under it.
 */
export function Sheet({
  title,
  heading,
  onClose,
  className,
  swipeGuard = "auto",
  footer,
  deleteAction,
  children,
}: {
  title: string;
  /** Editable heading shown instead of the title, which stays the dialog name. */
  heading?: ReactNode;
  onClose: () => void;
  className?: string;
  swipeGuard?: SheetSwipeGuard;
  footer?: ReactNode;
  deleteAction?: SheetDeleteAction;
  children: ReactNode;
}) {
  const hasFooter = Boolean(footer) || deleteAction !== undefined;
  const [popup, setPopup] = useState<HTMLDivElement | null>(null);
  const backdrop = useRef<HTMLDivElement>(null);
  const popupRef = useRef<HTMLDivElement | null>(null);
  const attach = useCallback((node: HTMLDivElement | null) => {
    popupRef.current = node;
    setPopup(node);
  }, []);
  useHostBackButton(onClose);
  useVerticalSwipeLock();
  useSheetSwipe(popup, backdrop, onClose, swipeGuard);
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop ref={backdrop} className="cv-sheet__backdrop" />
        <Dialog.Popup ref={attach} initialFocus={heading ? popupRef : undefined} className={cx("cv-sheet", hasFooter && "cv-sheet--footer", className)}>
          <header className="cv-sheet__head">
            <Dialog.Title className={heading ? "cv-sr-only" : "cv-sheet__title"}>{title}</Dialog.Title>
            {heading && <div className="cv-sheet__heading">{heading}</div>}
            <Dialog.Close className="cv-iconbtn" aria-label="Закрыть">
              <IconClose />
            </Dialog.Close>
          </header>
          <div className="cv-sheet__body">{children}</div>
          {hasFooter && (
            <div className="cv-sheet__foot">
              {footer}
              {deleteAction && (
                <button
                  type="button"
                  className="kb-link kb-link--danger cv-sheet__delete"
                  disabled={deleteAction.disabled || deleteAction.loading}
                  aria-busy={deleteAction.loading || undefined}
                  onClick={deleteAction.onClick}
                >
                  {deleteAction.label}
                </button>
              )}
            </div>
          )}
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
