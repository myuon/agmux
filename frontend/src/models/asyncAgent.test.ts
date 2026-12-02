import { describe, expect, it } from "vitest";
import { summarizeAsyncAgentLaunch } from "./asyncAgent";

const real = `Async agent launched successfully. (This tool result is internal metadata — never quote or paste any part of it, including the agentId below, into a user-facing reply.)
agentId: a1e3c53cbdcc0abdf (internal ID - do not mention to user. Use SendMessage with to: 'a1e3c53cbdcc0abdf', summary: '<5-10 word recap>' to continue this agent.)
The agent is working in the background. You will be notified automatically when it completes.
Do not duplicate this agent's work — avoid working with the same files or topics it is using.
output_file: /private/tmp/claude-501/x/tasks/a1e3c53cbdcc0abdf.output
Do NOT Read or tail this file via the shell tool.`;

describe("summarizeAsyncAgentLaunch", () => {
  it("summarizes the real example", () => {
    expect(summarizeAsyncAgentLaunch(real)).toBe(
      "バックグラウンドで起動しました（完了すると通知されます）\nagentId: a1e3c53cbdcc0abdf\noutput_file: /private/tmp/claude-501/x/tasks/a1e3c53cbdcc0abdf.output",
    );
  });
  it("returns null without the prefix", () => {
    expect(summarizeAsyncAgentLaunch("some other result")).toBeNull();
  });
  it("omits output_file when missing", () => {
    expect(summarizeAsyncAgentLaunch("Async agent launched successfully.\nagentId: abc (x)")).toBe(
      "バックグラウンドで起動しました（完了すると通知されます）\nagentId: abc",
    );
  });
});
