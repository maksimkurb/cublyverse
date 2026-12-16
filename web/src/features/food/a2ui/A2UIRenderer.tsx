import { lazy, Suspense, useCallback, useEffect, useState } from "react";

import { api, type FoodProposal, type FoodProposalA2UI } from "../../../api/client";
import { useApplyFoodProposal, useRejectFoodProposal } from "../data";
import { useHost } from "../../../host/HostContext";

const A2UIRendererCore = lazy(
  () => import("./A2UIRendererCore").then((mod) => ({ default: mod.A2UIRendererCore })),
);

/** Typed card fallback when A2UI cannot be loaded. Imported lazily to avoid a
 *  module cycle with ../Proposals and to keep its code out of the A2UI chunk. */
const ProposalCardFallback = lazy(
  () => import("../Proposals").then((mod) => ({ default: mod.ProposalCard })),
);

export interface A2UIRendererProps {
  spaceId: string;
  proposal: FoodProposal;
  currentUserId: string | null;
  /** Called after apply/reject so sheets can close. */
  onResolved?: () => void;
}

/**
 * Renders one pending proposal as an A2UI v1.0 surface fetched from
 * `GET /workspaces/{id}/food/proposals/{pid}/a2ui`. Falls back to the typed
 * `ProposalCard` when the surface cannot be loaded. The heavy `@a2ui/*`
 * runtime lives in a separate lazy chunk so the food screen chunk stays within
 * its size budget.
 */
export function A2UIRenderer({ spaceId, proposal, currentUserId, onResolved }: A2UIRendererProps) {
  const host = useHost();
  const apply = useApplyFoodProposal();
  const reject = useRejectFoodProposal();
  const [surface, setSurface] = useState<FoodProposalA2UI | null>(null);
  const [loadError, setLoadError] = useState<Error | null>(null);
  const [renderError, setRenderError] = useState<Error | null>(null);
  const [showTyped, setShowTyped] = useState(false);

  const loadSurface = useCallback(async () => {
    setLoadError(null);
    setRenderError(null);
    try {
      const { data, error: err } = await api.GET("/workspaces/{id}/food/proposals/{pid}/a2ui", {
        params: { path: { id: spaceId, pid: proposal.id } },
      });
      if (err || !data) {
        throw err ?? new Error("Не удалось загрузить поверхность");
      }
      setSurface(data as FoodProposalA2UI);
    } catch (cause) {
      setLoadError(cause instanceof Error ? cause : new Error(String(cause)));
    }
  }, [spaceId, proposal.id]);

  useEffect(() => {
    void loadSurface();
  }, [loadSurface]);

  const handleAction = useCallback(
    async (_actionName: string, context: Record<string, unknown>) => {
      const proposalId = context.proposal_id ?? proposal.id;
      const action = context.action;
      if (!proposalId || !action) {
        return;
      }
      try {
        if (action === "accept") {
          await apply.mutateAsync({
            params: { path: { id: spaceId, pid: String(proposalId) } },
            body: { skip_memories: [] },
          });
        } else if (action === "reject") {
          await reject.mutateAsync({
            params: { path: { id: spaceId, pid: String(proposalId) } },
          });
        } else if (action === "edit") {
          setShowTyped(true);
          return;
        }
        onResolved?.();
      } catch (cause) {
        await host.showAlert(`Не удалось: ${cause instanceof Error ? cause.message : String(cause)}`);
      }
    },
    [spaceId, proposal.id, apply, reject, host, onResolved],
  );

  const typedCard = (
    <ProposalCardFallback
      spaceId={spaceId}
      proposal={proposal}
      currentUserId={currentUserId}
      onResolved={onResolved}
    />
  );

  const showFallback = loadError || renderError || !surface || showTyped;

  return (
    <Suspense fallback={<p className="page__state" role="status">Загружаю интерактивную карточку…</p>}>
      {showFallback ? typedCard : <A2UIRendererCore surface={surface} onAction={handleAction} onError={setRenderError} />}
    </Suspense>
  );
}
