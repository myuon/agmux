import { describe, expect, it } from "vitest";
import { isSendMessageFailure, mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const failure = JSON.stringify({
  success: false,
  message:
    "Failed to send to uds:/tmp/cc-socks/7559.sock: ENOENT: no such file or directory, lstat '/tmp/cc-socks/7559.sock' — the peer process may have restarted, so this socket path is stale. Call ListAgents to get the current address.",
});

function toolCall(name: string, text: string) {
  const groups = mergeStreamEntries(
    asEntries([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name, input: { to: "uds:/tmp/cc-socks/7559.sock", message: "hi" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: [{ type: "text", text }] }] } },
    ]),
  );
  return groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
}

describe("SendMessage success:false result", () => {
  it("marks the tool call as an error even without is_error", () => {
    expect(toolCall("SendMessage", failure)).toMatchObject({ kind: "tool_call", isError: true });
  });

  it("does not mark a successful SendMessage as an error", () => {
    const ok = JSON.stringify({ success: true, message: "Message sent." });
    expect(toolCall("SendMessage", ok)).toMatchObject({ kind: "tool_call" });
    expect(toolCall("SendMessage", ok)).not.toMatchObject({ isError: true });
  });

  it("does not apply to other tools", () => {
    expect(toolCall("Bash", failure)).not.toMatchObject({ isError: true });
  });

  it("isSendMessageFailure handles non-JSON text", () => {
    expect(isSendMessageFailure("plain text")).toBe(false);
    expect(isSendMessageFailure(undefined)).toBe(false);
    expect(isSendMessageFailure("{broken")).toBe(false);
  });
});
