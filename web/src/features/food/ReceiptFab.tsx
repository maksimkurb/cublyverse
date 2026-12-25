import { lazy, Suspense, useState } from "react";

import { FabPortal } from "../../ui/fabs";
import { IconReceiptScan } from "../../ui/icons";
import { useOnline } from "./online";

// The scanner is heavy and opens only on tap: load it on demand, like the
// voice sheet, to keep the food chunk small.
const ReceiptScanner = lazy(() => import("./ReceiptScanner").then((module) => ({ default: module.ReceiptScanner })));

/**
 * The receipt scan button of the food shell, portalled into the bottom bar on
 * the food screens (recipe view included, never settings or onboarding). It
 * opens the receipt scanner in its sheet; the scanner adds to «Дома» through
 * `useApplyFoodReceipt`, which invalidates the food queries, so opening it
 * from another tab still refreshes the pantry.
 *
 * It is deliberately independent of `features.food_voice`: scanning a
 * receipt works even when voice is disabled. It is disabled offline.
 */
export function ReceiptFab({ workspaceId }: { workspaceId: string }) {
  const online = useOnline();
  const [open, setOpen] = useState(false);
  const label = online ? "Сканировать чек" : "Сканировать чек (нужна сеть)";

  return (
    <>
      <FabPortal>
        <div className="food-receipt-fab">
          <button
            type="button"
            className="food-scan-fab"
            disabled={!online}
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
