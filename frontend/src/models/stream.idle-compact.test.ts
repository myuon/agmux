import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const items = (entries: unknown[]) => mergeStreamEntries(asEntries(entries)).flatMap((g) => g.items);

describe("idle compact line", () => {
  it("shows that agmux compacted the session while the user was away", () => {
    const line = { type: "system", subtype: "agmux_idle_compact", context_tokens: 312345, idle_minutes: 17 };
    const boundary = { type: "system", subtype: "compact_boundary", compact_metadata: { trigger: "manual", pre_tokens: 312000 } };
    const got = items([line, boundary]);
    expect(got.map((i) => (i.kind === "system_event" ? i.eventType : i.kind))).toEqual(["idle_compact", "compact"]);
    const first = got[0];
    expect(first.kind === "system_event" && first.label).toContain("自動コンパクト");
    expect(first.kind === "system_event" && first.detail).toBe("(312k tokens・17分間アイドル)");
  });

  const marker = { type: "system", subtype: "agmux_idle_compact", context_tokens: 252985, idle_minutes: 16, agmux_synthetic: true };
  const command = { type: "user", message: { role: "user", content: "/compact" } };
  const userTexts = (entries: unknown[]) =>
    mergeStreamEntries(asEntries(entries))
      .filter((g) => g.role === "user")
      .flatMap((g) => g.items.map((i) => (i.kind === "text" ? i.text : i.kind)));

  it("does not show the /compact sent by agmux as a user message", () => {
    expect(userTexts([marker, command])).toEqual([]);
    expect(items([marker, command])).toHaveLength(1);
  });

  it("keeps a /compact typed by the user", () => {
    expect(userTexts([command])).toEqual(["/compact"]);
    const boundary = { type: "system", subtype: "compact_boundary", compact_metadata: { trigger: "manual", pre_tokens: 252985 } };
    expect(userTexts([marker, command, boundary, command])).toEqual(["/compact"]);
  });

  it("keeps another user message right after the idle compact line", () => {
    const other = { type: "user", message: { role: "user", content: "続けて" } };
    expect(userTexts([marker, other])).toEqual(["続けて"]);
  });
});
