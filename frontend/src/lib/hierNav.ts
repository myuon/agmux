// Hierarchical back navigation: keeps the browser history aligned with
// Top (/) -> Session (/sessions/:id) -> Artifact (/artifacts/:id) -> child artifact ...
// Pure helpers live here so they can be tested without React.

export type PrevMap = Record<string, string>;

export const PREV_STORAGE_KEY = "agmux:hierNavPrev";
export const MAX_PREV_ENTRIES = 200;

export function isSessionPath(pathname: string): boolean {
  return /^\/sessions\/[^/]+\/?$/.test(pathname);
}

export function isArtifactPath(pathname: string): boolean {
  return /^\/artifacts\/[^/]+\/?$/.test(pathname);
}

/** Moving between sessions is a lateral move (same level), so it should replace. */
export function isLateral(from: string, to: string): boolean {
  const strip = (p: string) => p.split(/[?#]/)[0];
  return isSessionPath(strip(from)) && isSessionPath(strip(to));
}

export interface NavigationEvent {
  type: "PUSH" | "REPLACE" | "POP";
  key: string;
  prevKey: string;
  prevPathname: string;
}

/** Returns a new map updated for a location change. */
export function recordNavigation(map: PrevMap, ev: NavigationEvent, max = MAX_PREV_ENTRIES): PrevMap {
  if (ev.type === "POP") return map;
  const next: PrevMap = { ...map };
  if (ev.type === "PUSH") {
    next[ev.key] = ev.prevPathname;
  } else if (ev.prevKey in map) {
    next[ev.key] = map[ev.prevKey];
  } else {
    delete next[ev.key];
  }
  const keys = Object.keys(next);
  if (keys.length > max) {
    // Object keeps insertion order for string keys: drop the oldest.
    for (const k of keys.slice(0, keys.length - max)) delete next[k];
  }
  return next;
}

/** Whether "up" can be done with history.back(). */
export function canGoBack(prev: string | undefined, parent: string | ((prev: string) => boolean)): boolean {
  if (prev === undefined) return false;
  return typeof parent === "function" ? parent(prev) : prev === parent;
}

export function loadPrevMap(): PrevMap {
  try {
    const raw = sessionStorage.getItem(PREV_STORAGE_KEY);
    return raw ? (JSON.parse(raw) as PrevMap) : {};
  } catch {
    return {};
  }
}

export function savePrevMap(map: PrevMap): void {
  try {
    sessionStorage.setItem(PREV_STORAGE_KEY, JSON.stringify(map));
  } catch {
    // ignore
  }
}
