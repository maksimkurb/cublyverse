import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { useHostBackButton } from "../host/HostContext";
import { IconClose } from "./icons";

/**
 * Dish photos (WebApp rework, item 4): a fixed-aspect thumbnail that never
 * jumps the layout while loading, and a full-screen lightbox on tap (tap or
 * swipe closes it). Missing photos render the placeholder block.
 */

export const PHOTO_PLACEHOLDER = "food/placeholder.svg";

/** True when the address needs the placeholder block instead of an image. */
export function isPhotoPlaceholder(url: string | null | undefined): boolean {
  return url === null || url === undefined || url === "" || url === PHOTO_PLACEHOLDER;
}

/**
 * Thumbnail with a fixed aspect ratio and lazy loading; `onOpen` (the
 * lightbox) fires on tap when the photo exists.
 */
export function Photo({
  url,
  alt,
  ratio = "1 / 1",
  className = "",
  eager = false,
  onOpen,
}: {
  url: string | null | undefined;
  alt: string;
  ratio?: string;
  className?: string;
  eager?: boolean;
  onOpen?: () => void;
}) {
  const [broken, setBroken] = useState(false);
  if (isPhotoPlaceholder(url) || broken) {
    return (
      <span className={`cv-photo cv-photo--empty ${className}`} style={{ aspectRatio: ratio }} role="img" aria-label="Фото нет">
        <span aria-hidden="true">🍲</span>
      </span>
    );
  }
  const img = (
    <img
      className={`cv-photo ${className}`}
      style={{ aspectRatio: ratio }}
      src={url as string}
      alt={onOpen ? "" : alt}
      loading={eager ? "eager" : "lazy"}
      draggable={false}
      onError={() => setBroken(true)}
    />
  );
  if (!onOpen) {
    return img;
  }
  return (
    <button type="button" className="cv-photo__open" aria-label={`Увеличить фото: ${alt}`} onClick={onOpen}>
      {img}
    </button>
  );
}

/** Full-screen photo: tap or swipe anywhere, Escape, or the host back button closes it. */
export function Lightbox({ url, alt, onClose }: { url: string; alt: string; onClose: () => void }) {
  useHostBackButton(onClose);
  const closeRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    closeRef.current?.focus();
  }, []);
  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") {
        onClose();
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);
  const [start, setStart] = useState<{ x: number; y: number } | null>(null);
  const close = useCallback(() => onClose(), [onClose]);

  return createPortal(
    <div
      className="cv-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={`Фото: ${alt}`}
      onClick={close}
      onTouchStart={(event) => {
        const touch = event.touches[0];
        if (touch) {
          setStart({ x: touch.clientX, y: touch.clientY });
        }
      }}
      onTouchEnd={(event) => {
        const touch = event.changedTouches[0];
        if (start && touch && (Math.abs(touch.clientX - start.x) > 40 || Math.abs(touch.clientY - start.y) > 40)) {
          close();
        }
      }}
    >
      <img className="cv-lightbox__img" src={url} alt={alt} draggable={false} />
      <button type="button" ref={closeRef} className="cv-lightbox__close" aria-label="Закрыть фото" onClick={close}>
        <IconClose />
      </button>
    </div>,
    document.body,
  );
}
