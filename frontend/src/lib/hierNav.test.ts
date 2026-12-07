import { describe, expect, it } from "vitest";
import { canGoBack, isArtifactPath, isLateral, isSessionPath, recordNavigation } from "./hierNav";

describe("hierNav", () => {
  it("matches paths", () => {
    expect(isSessionPath("/sessions/a")).toBe(true);
    expect(isSessionPath("/sessions/a/x")).toBe(false);
    expect(isArtifactPath("/artifacts/a")).toBe(true);
    expect(isArtifactPath("/")).toBe(false);
  });
  it("lateral only between sessions", () => {
    expect(isLateral("/sessions/a", "/sessions/b?x=1")).toBe(true);
    expect(isLateral("/", "/sessions/b")).toBe(false);
    expect(isLateral("/artifacts/a", "/sessions/b")).toBe(false);
  });
  it("records push, carries over replace, ignores pop", () => {
    let m = recordNavigation({}, { type: "PUSH", key: "k2", prevKey: "k1", prevPathname: "/" });
    expect(m).toEqual({ k2: "/" });
    m = recordNavigation(m, { type: "REPLACE", key: "k3", prevKey: "k2", prevPathname: "/sessions/a" });
    expect(m).toEqual({ k2: "/", k3: "/" });
    expect(recordNavigation(m, { type: "POP", key: "k2", prevKey: "k3", prevPathname: "x" })).toBe(m);
  });
  it("replace of unknown entry clears stale record", () => {
    const m = recordNavigation({ k3: "/old" }, { type: "REPLACE", key: "k3", prevKey: "k9", prevPathname: "/" });
    expect(m).toEqual({});
  });
  it("caps size dropping oldest", () => {
    let m = {};
    for (let i = 0; i < 5; i++) m = recordNavigation(m, { type: "PUSH", key: `k${i}`, prevKey: "p", prevPathname: "/" }, 3);
    expect(Object.keys(m)).toEqual(["k2", "k3", "k4"]);
  });
  it("canGoBack with path or predicate", () => {
    expect(canGoBack("/sessions/a", "/sessions/a")).toBe(true);
    expect(canGoBack("/", "/sessions/a")).toBe(false);
    expect(canGoBack(undefined, "/")).toBe(false);
    expect(canGoBack("/artifacts/x", (p) => isArtifactPath(p))).toBe(true);
  });
});
