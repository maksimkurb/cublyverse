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

/**
 * The A2UI processor silently skips a child id that does not exist. A missing
 * action button would then leave a proposal card with no way to accept or
 * reject it, so reject such surfaces and let the typed fallback card render.
 */
export function findMissingSurfaceReference(surface: FoodProposalA2UI): string | null {
  const components = (surface as unknown as { createSurface?: { components?: unknown } }).createSurface?.components;
  if (!Array.isArray(components) || components.length === 0) {
    return "A2UI: пустая поверхность";
  }
  const ids = new Set<string>();
  for (const item of components) {
    const id = (item as { id?: unknown }).id;
    if (typeof id === "string") {
      ids.add(id);
    }
  }
  for (const item of components) {
    const comp = item as { id?: unknown; child?: unknown; children?: unknown };
    const refs: string[] = [];
    if (typeof comp.child === "string") {
      refs.push(comp.child);
    }
    if (Array.isArray(comp.children)) {
      for (const child of comp.children) {
        if (typeof child === "string") {
          refs.push(child);
        }
      }
    }
    for (const ref of refs) {
      if (!ids.has(ref)) {
        return `A2UI: компонент ${String(comp.id)} ссылается на отсутствующий ${ref}`;
      }
    }
  }
  return null;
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

      const missing = findMissingSurfaceReference(surface);
      if (missing) {
        throw new Error(missing);
      }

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
