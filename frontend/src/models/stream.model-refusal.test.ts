import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

describe("system model_refusal_no_fallback event", () => {
  it("shows a warning with the refusal explanation", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "system",
          subtype: "model_refusal_no_fallback",
          original_model: "claude-opus-5-5",
          request_id: "req_xxx",
          api_refusal_category: "reasoning_extraction",
          api_refusal_explanation: "This request was blocked as it seems to violate the Terms of Service.",
          refused_user_message_uuid: "9935e8ed-c46e-4779-a640-6f049254a43f",
          content: "",
        },
      ]),
    );
    expect(groups).toHaveLength(1);
    expect(groups[0].items[0]).toMatchObject({
      kind: "system_event",
      eventType: "model_refusal_no_fallback",
      label: "⚠ メッセージがモデルに拒否されました (claude-opus-5-5)",
      detail: "This request was blocked as it seems to violate the Terms of Service.",
    });
  });

  it("falls back when fields are missing", () => {
    const groups = mergeStreamEntries(asEntries([{ type: "system", subtype: "model_refusal_no_fallback" }]));
    expect(groups[0].items[0]).toMatchObject({
      kind: "system_event",
      label: "⚠ メッセージがモデルに拒否されました",
    });
  });
});

describe("system model_refusal_fallback event", () => {
  const event = {
    type: "system",
    subtype: "model_refusal_fallback",
    trigger: "refusal",
    direction: "retry",
    scope: "session",
    original_model: "claude-opus-5-6",
    fallback_model: "claude-opus-5-5",
    api_refusal_category: "frontier_llm",
    api_refusal_explanation: "This request was blocked by our safety classifiers.",
    retracted_message_uuids: ["737f0475-f9d1-49fd-afbf-7119a80a139c"],
  };
  const parse = (line: unknown) => mergeStreamEntries(asEntries([line]))[0].items[0];

  it("shows the model switch, the retraction and the explanation", () => {
    expect(parse(event)).toMatchObject({
      kind: "system_event",
      eventType: "model_refusal_fallback",
      label: "⚠ モデルに拒否されたため、別のモデルに切り替えました (claude-opus-5-6 → claude-opus-5-5)",
      detail:
        "切り替え前のモデルによる途中までの応答は撤回されました。\nThis request was blocked by our safety classifiers.",
    });
  });

  it("does not mention a retraction when no message was retracted", () => {
    expect(parse({ ...event, retracted_message_uuids: [] })).toMatchObject({
      detail: "This request was blocked by our safety classifiers.",
    });
  });

  it("falls back when fields are missing", () => {
    const item = parse({ type: "system", subtype: "model_refusal_fallback" });
    expect(item).toMatchObject({
      kind: "system_event",
      label: "⚠ モデルに拒否されたため、別のモデルに切り替えました",
    });
    expect(item).toHaveProperty("detail", undefined);
  });
});
