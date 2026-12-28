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
});
