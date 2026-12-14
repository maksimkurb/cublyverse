/**
 * Progress of a week generation. Today generation is one synchronous
 * mutation, so the bar is indeterminate (no invented percentages); when a
 * future async generator reports real stages, pass `progress` (0..1) and a
 * stage `label` — the determinate width and ARIA values come from the props.
 */
export function GenerationProgress({ label, progress }: { label: string; progress?: number | null }) {
  const determinate = progress !== undefined && progress !== null;
  const clamped = determinate ? Math.min(1, Math.max(0, progress)) : null;
  return (
    <div
      className="food-genprogress"
      role="progressbar"
      aria-label={label}
      aria-valuemin={determinate ? 0 : undefined}
      aria-valuemax={determinate ? 100 : undefined}
      aria-valuenow={clamped !== null ? Math.round(clamped * 100) : undefined}
    >
      <p className="food-genprogress__label" aria-live="polite">
        {label}
      </p>
      <span className="food-genprogress__track" aria-hidden="true">
        {determinate ? (
          <span className="food-genprogress__fill" style={{ width: `${(clamped ?? 0) * 100}%` }} />
        ) : (
          <span className="food-genprogress__fill food-genprogress__fill--indeterminate" />
        )}
      </span>
    </div>
  );
}
