import { lazy, Suspense, useState } from "react";

import { FabPortal } from "../../ui/fabs";
import { IconReceiptScan } from "../../ui/icons";
import { useOnline } from "./online";

// The scanner is heavy and opens only on tap: load it on demand, like the
// voice sheet, to keep the food chunk small.
const ReceiptScanner = lazy(() => import("./ReceiptScanner").then((module) => ({ default: module.ReceiptScanner })));

/**
 * Compact receipt-scan FAB of the food shell: a round surface button in the
 * bottom-right corner directly above the voice mic, on the same screens
 * (recipe view included, never settings or onboarding). It opens the receipt
 * scanner in its sheet; the scanner adds to «Дома» through
 * `useApplyFoodReceipt`, which invalidates the food queries, so opening it
 * from another tab still refreshes the pantry.
 *
 * It is deliberately independent of `features.food_voice`: scanning a
 * receipt works even when voice is disabled. It hides with the mic on scroll
 * down (same reducer) and is disabled offline.
 */
export function ReceiptFab({ workspaceId }: { workspaceId: string }) {
  const online = useOnline();
  // The scan button lives in the bottom ask bar now and stays visible.
  const hidden = false;
  const [open, setOpen] = useState(false);
  const label = online ? "Сканировать чек" : "Сканировать чек (нужна сеть)";

  return (
    <>
      <FabPortal>
        <div className="food-receipt-fab">
          <button
            type="button"
            className={hidden ? "food-scan-fab food-scan-fab--hidden" : "food-scan-fab"}
            disabled={!online}
            tabIndex={hidden ? -1 : undefined}
            aria-hidden={hidden || undefined}
            title={label}
            aria-label={label}
            onClick={() => setOpen(true)}
          >
            <IconReceiptScan size={22} aria-hidden="true" />
          </button>
        </div>
      </FabPortal>
      {open && (
        <Suspense fallback={null}>
          <ReceiptScanner workspaceId={workspaceId} onClose={() => setOpen(false)} />
        </Suspense>
      )}
    </>
  );
}
