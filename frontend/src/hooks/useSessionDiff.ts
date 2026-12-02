import { useEffect, useState } from "react";
import { api, type DiffFile } from "../api/client";
import { visibleInterval } from "./usePageVisible";

/** Poll interval of the diff (summary and, while open, the full diff). */
export const DIFF_POLL_MS = 10000;

/**
 * Loads once now, then every `ms` while the tab is visible (paused while
 * hidden, refreshed once on resume). Returns a stop function.
 */
export function startDiffPolling(load: () => void, ms: number = DIFF_POLL_MS): () => void {
  load();
  return visibleInterval(load, ms);
}

/**
 * Full working-tree diff of a session, fetched only while `open` is true (the
 * diff view is shown). The full diff can be several MB, so nothing is fetched
 * while it is closed; the server answers unchanged polls with 304 via ETag.
 * Returns null until the first response arrives.
 */
export function useSessionDiff(sessionId: string | undefined, open: boolean): DiffFile[] | null {
  const [files, setFiles] = useState<DiffFile[] | null>(null);
  useEffect(() => {
    if (!open || !sessionId) return;
    let cancelled = false;
    const stop = startDiffPolling(() => {
      api.getDiff(sessionId).then((r) => {
        if (!cancelled) setFiles(r.files ?? []);
      }).catch(() => {});
    });
    return () => {
      cancelled = true;
      stop();
    };
  }, [sessionId, open]);
  return files;
}
