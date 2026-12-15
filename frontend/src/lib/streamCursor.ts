// Cursor-based dedupe for persisted stream lines delivered by stream_update
// broadcasts and catch-up fetches (`?after=<cursor>`).
//
// `total` is the number of persisted lines after this update, so the lines it
// carries occupy the indices [total - lines.length, total - 1]. Anything below
// the cursor was already applied (the initial snapshot, an earlier broadcast,
// or the same lines fetched again by a catch-up) and must be dropped,
// otherwise the line renders twice (issues #709, #1029). Content-based dedupe
// is not usable: the same line legitimately repeats (e.g. running the same
// command twice).
//
// A shrinking `total` means the persisted stream was reset (context cleared
// from another tab or the CLI); the stale cursor is dropped (`reset`) instead
// of silently discarding every line that follows.
export function applyStreamCursor<T>(
  lines: T[],
  total: number,
  cursor: number | null,
): { fresh: T[]; nextCursor: number; reset: boolean } {
  const reset = cursor !== null && total < cursor;
  const effective = reset ? null : cursor;
  let fresh = lines;
  if (effective !== null && lines.length > 0) {
    const firstIndex = total - lines.length;
    const skip = Math.min(Math.max(effective - firstIndex, 0), lines.length);
    if (skip > 0) fresh = lines.slice(skip);
  }
  // Advance the cursor so a later catch-up fetches only what is truly new.
  const nextCursor = effective === null ? total : Math.max(effective, total);
  return { fresh, nextCursor, reset };
}
