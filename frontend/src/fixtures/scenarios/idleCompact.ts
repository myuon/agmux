// agmux の idle_compact が送った /compact(吹き出しにしない)と、ユーザーが手で入力した /compact(吹き出しのまま)
export const idleCompactLines = [
  { type: "user", message: { role: "user", content: "テストを直して" } },
  { type: "assistant", message: { id: "msg_idle_1", role: "assistant", content: [{ type: "text", text: "直しました。" }] } },
  { type: "system", subtype: "agmux_idle_compact", context_tokens: 252985, idle_minutes: 16, agmux_synthetic: true },
  { type: "user", message: { role: "user", content: "/compact" } },
  { type: "system", subtype: "status", status: "compacting" },
  { type: "system", subtype: "status", status: null, compact_result: "success" },
  { type: "system", subtype: "compact_boundary", compact_metadata: { trigger: "manual", pre_tokens: 252985 } },
  { type: "assistant", message: { id: "msg_idle_2", role: "assistant", content: [{ type: "text", text: "次は手で入力した /compact です。" }] } },
  { type: "user", message: { role: "user", content: "/compact" } },
  { type: "system", subtype: "compact_boundary", compact_metadata: { trigger: "manual", pre_tokens: 41000 } },
];
