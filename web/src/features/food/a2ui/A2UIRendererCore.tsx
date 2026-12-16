import { useEffect, useRef, useState } from "react";
import { MessageProcessor, type SurfaceModel } from "@a2ui/web_core";
import { A2uiSurface, type ReactCatalogComponent } from "@a2ui/react";
import { foodCatalog } from "./catalog";
import type { FoodProposalA2UI } from "../../../api/client";

export interface A2UIRendererCoreProps {
  surface: FoodProposalA2UI;
  onAction: (actionName: string, context: Record<string, unknown>) => void;
  onError?: (error: Error) => void;
}

export function A2UIRendererCore({ surface, onAction, onError }: A2UIRendererCoreProps) {
  const onActionRef = useRef(onAction);
  onActionRef.current = onAction;
  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;
  const [model, setModel] = useState<SurfaceModel<ReactCatalogComponent> | null>(null);
  const [error, setError] = useState<Error | null>(null);

  useEffect(() => {
    let cancelled = false;
    let processor: MessageProcessor | null = null;

    try {
      const fail = (cause: unknown) => {
        if (cancelled) {
          return;
        }
        const err = cause instanceof Error ? cause : new Error(String(cause));
        setError(err);
        setModel(null);
        onErrorRef.current?.(err);
      };

      processor = new MessageProcessor([foodCatalog] as never, (action) => {
        if (!cancelled) {
          onActionRef.current(action.name, (action.context ?? {}) as Record<string, unknown>);
        }
      }, {
        errorHandler: (problem) => {
          const message = (problem as { error?: { message?: string } }).error?.message;
          fail(new Error(message || "A2UI: ошибка поверхности"));
        },
      });

      // FoodProposalA2UI matches the A2UI v1.0 CreateSurfaceMessage envelope.
      processor.processMessages([surface as never]);

      if (!cancelled) {
        const surf = processor.model.getSurface(surface.createSurface.surfaceId);
        if (!surf) {
          throw new Error("Поверхность не создана");
        }
        setModel(surf as unknown as SurfaceModel<ReactCatalogComponent>);
        setError(null);
      }
    } catch (cause) {
      if (!cancelled) {
        const err = cause instanceof Error ? cause : new Error(String(cause));
        setError(err);
        setModel(null);
        onErrorRef.current?.(err);
      }
    }

    return () => {
      cancelled = true;
      processor?.dispose();
    };
  }, [surface]);

  if (error) {
    return null;
  }
  if (!model) {
    return null;
  }

  return <A2uiSurface surface={model} />;
}
