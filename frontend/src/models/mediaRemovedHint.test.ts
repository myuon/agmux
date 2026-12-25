import { describe, expect, it } from "vitest";
import { stripMediaRemovedHint } from "./mediaRemovedHint";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const RAW = "API Error: an image in the conversation could not be processed and was removed. Re-read the file with a different approach if you still need it.";

describe("stripMediaRemovedHint", () => {
  it("drops the model-facing instruction and keeps the fact", () => {
    expect(stripMediaRemovedHint(RAW)).toBe("API Error: an image in the conversation could not be processed and was removed.");
  });

  it("leaves other texts unchanged", () => {
    expect(stripMediaRemovedHint("API Error: 500 Internal server error")).toBe("API Error: 500 Internal server error");
    expect(stripMediaRemovedHint("Re-read the file with a different approach if you still need it.")).toBe("Re-read the file with a different approach if you still need it.");
  });
});

describe("mergeStreamEntries with a media_removed API error", () => {
  it("shows the assistant text without the instruction", () => {
    const entries = [
      { type: "assistant", message: { model: "<synthetic>", role: "assistant", content: [{ type: "text", text: RAW }] }, error: "invalid_request", is_api_error_message: true, api_error: "media_removed" },
    ] as unknown as StreamEntry[];
    const groups = mergeStreamEntries(entries);
    const texts = groups.flatMap((g) => g.items).filter((i) => i.kind === "text").map((i) => (i as { text: string }).text);
    expect(texts).toEqual(["API Error: an image in the conversation could not be processed and was removed."]);
  });
});
