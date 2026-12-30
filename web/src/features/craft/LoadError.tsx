import { describeApiError } from "../../api/errors";
import { Notice } from "../../ui/controls";

/** What did not load, why, and «Повторить». */
export function LoadError({ what, error, onRetry }: { what: string; error: unknown; onRetry?: () => void }) {
  return (
    <Notice tone="error">
      <span>
        Не удалось загрузить {what}: {describeApiError(error)}{" "}
        {onRetry && (
          <button type="button" className="kb-link" onClick={onRetry}>
            Повторить
          </button>
        )}
      </span>
    </Notice>
  );
}
