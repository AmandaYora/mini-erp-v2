import type { CSSProperties, ReactNode } from "react";
import { EmptyState } from "@/shared/components/feedback/empty-state";
import { ErrorState } from "@/shared/components/feedback/error-state";
import { TableSkeleton } from "@/shared/components/feedback/skeleton";
import { ScrollRegion } from "@/shared/components/ui/scroll-region";
import { cn } from "@/shared/lib/cn";

export type AccountingRowKind = "line" | "group" | "subtotal" | "total";

export interface AccountingColumn<T> {
  id: string;
  header: string;
  align?: "left" | "right";
  /** Lebar tetap, mis. "9rem". Default: membagi sisa ruang, tidak pernah lebih sempit dari `minWidth`. */
  width?: string;
  /** Lebar minimum kolom tanpa `width` (default 11rem). */
  minWidth?: string;
  /**
   * Di wadah sempit (HP, tablet): `hide` = disembunyikan karena isinya sudah ditumpuk di kolom lain
   * lewat `<NarrowOnly>`; `pin` = tetap di kiri saat angka digulir.
   */
  narrow?: "hide" | "pin";
  render: (row: T) => ReactNode;
}

export interface AccountingTableProps<T> {
  columns: AccountingColumn<T>[];
  rows: T[] | null | undefined;
  rowKey: (row: T) => string | number;
  /** line (default) · group (judul golongan, melebar penuh) · subtotal (garis atas) · total (garis atas tebal). */
  rowKind?: (row: T) => AccountingRowKind;
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyDescription?: string;
  /** Label aksesibel tabel. */
  caption: string;
  /** Tinggi maksimum sebelum digulir di dalam; header tetap menempel. */
  maxHeight?: string;
}

const ROW_CLASS: Record<AccountingRowKind, string> = {
  line: "border-b border-border bg-card",
  group: "border-b border-border bg-background font-semibold text-foreground",
  subtotal: "border-t border-input border-b border-b-border bg-card font-semibold text-foreground",
  total: "border-t-2 border-input bg-background font-semibold text-foreground",
};

/** Isi yang hanya tampil saat kolom asalnya (`narrow: "hide"`) disembunyikan. */
export function NarrowOnly({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cn("@3xl:hidden", className)}>{children}</span>;
}

/** Nama dengan keterangan kecil (kode, tipe) di bawahnya saat kolom keterangan itu disembunyikan. */
export function StackedName({ name, detail }: { name: string; detail?: string }) {
  return (
    <>
      {name}
      {detail && <NarrowOnly className="block text-xs text-muted-foreground">{detail}</NarrowOnly>}
    </>
  );
}

const DEFAULT_MIN = "11rem";

/**
 * Lebar tabel dihitung dari kolomnya. Dulu lebarnya ditulis tangan per halaman dan bisa lebih kecil dari
 * jumlah kolom tetapnya, sehingga kolom nama menyusut ke nol dan teksnya menimpa kolom sebelah.
 */
function layout<T>(columns: AccountingColumn<T>[]) {
  const mins = columns.map((c) => c.width ?? c.minWidth ?? DEFAULT_MIN);
  return {
    template: columns.map((c, i) => c.width ?? `minmax(${mins[i]},1fr)`).join(" "),
    minWidth: `calc(${mins.join(" + ")})`,
  };
}

const ROW_GRID = "grid [grid-template-columns:var(--cols-narrow)] @3xl:[grid-template-columns:var(--cols)]";

/** Kelas responsif satu sel menurut perannya di wadah sempit. */
function narrowClass(narrow: "hide" | "pin" | undefined): string | false {
  if (narrow === "hide") return "@max-3xl:hidden";
  if (narrow === "pin") return "@max-3xl:sticky @max-3xl:left-0 @max-3xl:z-[1] bg-inherit @max-3xl:pl-5";
  return false;
}

/**
 * Tabel laporan gaya akuntansi (PLAN §7 T5): header menempel, baris golongan tebal, subtotal bergaris
 * atas, kolom angka rata kanan. Dibangun dengan grid ber-ARIA (bukan elemen tabel mentah) supaya baris
 * golongan bisa melebar penuh dan baris total sejajar dengan kolomnya. Angka diberikan lewat
 * `<Money accounting />` oleh pemanggil.
 */
export function AccountingTable<T>({
  columns,
  rows: rowsProp,
  rowKey,
  rowKind,
  loading = false,
  error,
  onRetry,
  emptyTitle = "Belum ada data",
  emptyDescription,
  caption,
  maxHeight = "70vh",
}: AccountingTableProps<T>) {
  const rows = rowsProp ?? [];
  if (error) return <ErrorState message={error} onRetry={onRetry} className="m-4" />;
  if (loading && rows.length === 0) return <TableSkeleton />;
  if (rows.length === 0) return <EmptyState title={emptyTitle} description={emptyDescription} />;

  const wide = layout(columns);
  const narrow = layout(columns.filter((c) => c.narrow !== "hide"));
  const vars = {
    "--cols": wide.template,
    "--cols-narrow": narrow.template,
    "--min": wide.minWidth,
    "--min-narrow": narrow.minWidth,
  } as CSSProperties;
  const cellBase = "min-w-0 px-4 py-[var(--row-py)] text-sm first:pl-5 last:pr-5";

  return (
    <div aria-busy={loading || undefined} className={cn(loading && "opacity-60 transition-opacity")}>
      <ScrollRegion label={`Gulir ${caption}`} maxHeight={maxHeight} className="@container">
        <div
          role="table"
          aria-label={caption}
          className="[min-width:var(--min-narrow)] @3xl:[min-width:var(--min)]"
          style={vars}
        >
          <div role="rowgroup" className="sticky top-0 z-10">
            <div role="row" className={cn(ROW_GRID, "border-b border-border bg-background")}>
              {columns.map((c) => (
                <div
                  key={c.id}
                  role="columnheader"
                  className={cn(
                    "px-4 py-2.5 text-xs font-semibold whitespace-nowrap text-muted-foreground first:pl-5 last:pr-5",
                    c.align === "right" ? "text-right" : "text-left",
                    narrowClass(c.narrow),
                  )}
                >
                  {c.header}
                </div>
              ))}
            </div>
          </div>
          <div role="rowgroup">
            {rows.map((row) => {
              const kind = rowKind?.(row) ?? "line";
              const cols = kind === "group" ? columns.slice(0, 1) : columns;
              return (
                <div
                  key={rowKey(row)}
                  role="row"
                  className={cn(kind === "group" ? "grid grid-cols-1" : ROW_GRID, ROW_CLASS[kind])}
                >
                  {cols.map((c) => (
                    <div
                      key={c.id}
                      role="cell"
                      className={cn(
                        cellBase,
                        "text-foreground",
                        c.align === "right" ? "text-right" : "text-left",
                        kind !== "group" && narrowClass(c.narrow),
                      )}
                    >
                      {c.render(row)}
                    </div>
                  ))}
                </div>
              );
            })}
          </div>
        </div>
      </ScrollRegion>
    </div>
  );
}
