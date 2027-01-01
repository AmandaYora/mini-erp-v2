import { useEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "@/shared/lib/cn";

/**
 * Area tabel yang menggulir di dalam kartunya. Selama masih ada kolom di kanan yang belum terlihat,
 * tepi kanannya berbayang: tanpa itu kolom angka di HP tampak seolah tidak ada.
 */
export function ScrollRegion({
  label,
  maxHeight,
  className,
  children,
}: {
  label: string;
  maxHeight: string;
  className?: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState(false);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const update = () => setMore(el.scrollLeft + el.clientWidth < el.scrollWidth - 2);
    update();
    el.addEventListener("scroll", update, { passive: true });
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    observer?.observe(el);
    if (el.firstElementChild) observer?.observe(el.firstElementChild);
    return () => {
      el.removeEventListener("scroll", update);
      observer?.disconnect();
    };
  }, []);

  return (
    <div className={cn("relative", className)}>
      <div ref={ref} className="overflow-auto" style={{ maxHeight }} role="region" aria-label={label} tabIndex={0}>
        {children}
      </div>
      {more && (
        <div
          aria-hidden
          data-slot="scroll-more"
          className="pointer-events-none absolute inset-y-0 right-0 z-20 w-6 bg-linear-to-l from-foreground/15 to-transparent"
        />
      )}
    </div>
  );
}
