import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { useHostBackButton, useVerticalSwipeLock } from "../host/HostContext";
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

export interface CoverPhotoState {
  url: string;
  /** The photo exists and did not fail to load. */
  usable: boolean;
  /** Height / width for the header, close to the photo's own proportions. */
  ratio: number;
  onLoad: (width: number, height: number) => void;
  onError: () => void;
}

/**
 * State of a full-width header photo (HeroHeader `cover`): the box takes the
 * proportions of the picture between `min` and `max` once it is loaded.
 */
export function useCoverPhoto(url: string | null | undefined, min: number, max: number): CoverPhotoState {
  const [known, setKnown] = useState<{ url: string; ratio: number | null } | null>(null);
  const current = known !== null && known.url === url ? known : null;
  const address = url ?? "";
  return {
    url: address,
    usable: !isPhotoPlaceholder(url) && !(current !== null && current.ratio === null),
    ratio: Math.min(max, Math.max(min, current?.ratio ?? 0.75)),
    onLoad: (width, height) => {
      if (width > 0 && height > 0) {
        setKnown({ url: address, ratio: height / width });
      }
    },
    onError: () => setKnown({ url: address, ratio: null }),
  };
}

/** The picture itself; with `zoom` a tap opens it full screen. */
export function CoverPhoto({ photo, alt, zoom = false }: { photo: CoverPhotoState; alt: string; zoom?: boolean }) {
  const [open, setOpen] = useState(false);
  const img = (
    <img
      src={photo.url}
      alt={zoom ? "" : alt}
      draggable={false}
      onLoad={(event) => photo.onLoad(event.currentTarget.naturalWidth, event.currentTarget.naturalHeight)}
      onError={photo.onError}
    />
  );
  if (!zoom) {
    return <span className="kb-photo">{img}</span>;
  }
  return (
    <>
      <button type="button" className="kb-photo kb-photo--zoom" aria-label={`Увеличить фото: ${alt}`} onClick={() => setOpen(true)}>
        {img}
      </button>
      {open && <Lightbox url={photo.url} alt={alt} onClose={() => setOpen(false)} />}
    </>
  );
}

/** Full-screen photo: tap or swipe anywhere, Escape, or the host back button closes it. */
export function Lightbox({ url, alt, onClose }: { url: string; alt: string; onClose: () => void }) {
  useHostBackButton(onClose);
  useVerticalSwipeLock();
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
