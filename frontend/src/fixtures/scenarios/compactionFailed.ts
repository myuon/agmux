// idle_compact sent /compact, but it failed because of the weekly limit.
const error = "Error during compaction: You've hit your weekly limit · resets Dec 13 at 12am (Asia/Tokyo)";

export const compactionFailedLines = [
  { type: "system", subtype: "agmux_idle_compact", agmux_synthetic: true, context_tokens: 253166, idle_minutes: 15 },
  { type: "user", message: { role: "user", content: "/compact" } },
  { type: "system", subtype: "status", status: "compacting" },
  { type: "system", subtype: "status", status: null, compact_result: "failed", compact_error: error },
  {
    type: "assistant",
    message: { id: "msg-compact-failed", model: "<synthetic>", role: "assistant", type: "message", content: [{ type: "text", text: error }] },
    parent_tool_use_id: null,
  },
];
