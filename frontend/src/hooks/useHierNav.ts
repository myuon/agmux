import { useCallback, useEffect, useRef } from "react";
import { useLocation, useNavigate, useNavigationType, type NavigateOptions } from "react-router-dom";
import { canGoBack, isLateral, loadPrevMap, recordNavigation, savePrevMap } from "../lib/hierNav";

/** Mount once in the app root: records where each history entry was opened from. */
export function useHierNavTracker() {
  const location = useLocation();
  const type = useNavigationType();
  const last = useRef<{ key: string; pathname: string } | null>(null);
  useEffect(() => {
    const prev = last.current;
    last.current = { key: location.key, pathname: location.pathname };
    if (!prev || prev.key === location.key) return;
    const map = loadPrevMap();
    const next = recordNavigation(map, {
      type,
      key: location.key,
      prevKey: prev.key,
      prevPathname: prev.pathname,
    });
    if (next !== map) savePrevMap(next);
  }, [location.key, location.pathname, type]);
}

/**
 * Go one level up. If the previous history entry is the parent (a path, or any
 * path accepted by the predicate) go back; otherwise replace the current entry
 * with `fallback`.
 */
export function useNavigateUp() {
  const navigate = useNavigate();
  const location = useLocation();
  return useCallback(
    (parent: string | ((prev: string) => boolean), fallback: string, opts?: NavigateOptions) => {
      const prev = loadPrevMap()[location.key];
      if (canGoBack(prev, parent)) {
        navigate(-1);
      } else {
        navigate(fallback, { ...opts, replace: true });
      }
    },
    [navigate, location.key],
  );
}

/** Navigate to a session; replaces the entry when already on a session page. */
export function useSessionNavigate() {
  const navigate = useNavigate();
  const location = useLocation();
  return useCallback(
    (id: string, opts?: NavigateOptions) => {
      const to = `/sessions/${id}`;
      navigate(to, { ...opts, replace: opts?.replace ?? isLateral(location.pathname, to) });
    },
    [navigate, location.pathname],
  );
}

/** `replace` prop value for <Link to="/sessions/..."> */
export function useSessionLinkReplace(): boolean {
  const location = useLocation();
  return isLateral(location.pathname, "/sessions/x");
}
