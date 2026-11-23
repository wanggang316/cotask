import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";

/**
 * An image enlarged to the size of the window. A click anywhere, the close button or
 * Escape closes it. It is in a portal, so a panel that clips or transforms
 * its content does not change its position.
 */
export function ImageViewer({ src, alt, onClose }: { src: string; alt: string; onClose: () => void }) {
  const closeRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    closeRef.current?.focus();
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      previous?.focus();
    };
  }, [onClose]);

  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      aria-label={alt}
      onClick={onClose}
      className="fixed inset-0 z-50 flex cursor-zoom-out items-center justify-center p-6 sm:p-12"
    >
      <div className="fixed inset-0 animate-fade bg-black/80 backdrop-blur-[3px]" aria-hidden />
      {/* The image fills the free space, so a small image is enlarged too. */}
      <img src={src} alt={alt} className="relative h-full w-full animate-scale-in object-contain" />
      <button
        ref={closeRef}
        onClick={onClose}
        aria-label="Close"
        className="absolute right-3 top-3 rounded-[var(--radius-sm)] p-1.5 text-white/70 transition-colors hover:bg-white/10 hover:text-white focus-ring"
      >
        <X size={18} />
      </button>
    </div>,
    document.body,
  );
}
