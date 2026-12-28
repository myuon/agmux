import { describe, expect, it } from "vitest";
import { formatSendMessageResult } from "./tool";

describe("formatSendMessageResult", () => {
  it("shows the queued message without the resend instruction", () => {
    const input =
      '{"success":true,"message":"Message queued for delivery to acac6e534e7818f32 at its next tool round. If it finishes first, it is resumed with the message and notifies again, so wait for that notification before resending.","pin":{"id":"acac6e534e7818f32","name":"acac6e534e7818f32","ref":"a01fa1"}}';
    expect(formatSendMessageResult(input)).toBe(
      "Message queued for delivery to acac6e534e7818f32 at its next tool round.",
    );
  });

  it("shows the resuming message", () => {
    const input =
      '{"success":true,"message":"Resuming agent a493e5f","resumedAgentId":"a493e5f1e2352d2b7","pin":{"id":"a493e5f1e2352d2b7","name":"a493e5f1e2352d2b7","ref":"a37955"}}';
    expect(formatSendMessageResult(input)).toBe("Resuming agent a493e5f");
  });

  it("shows the resumed stopped agent without the notification note and output path", () => {
    const input =
      '{"success":true,"message":"Agent \\"abb312eeaca6af02a\\" was stopped (completed); resumed it in the background with your message. You\'ll be notified when it finishes. Output: /private/tmp/claude-501/-Users-x/756fa80b/tasks/abb312eeaca6af02a.output","resumedAgentId":"abb312eeaca6af02a","pin":{"id":"abb312eeaca6af02a","name":"abb312eeaca6af02a","ref":"881165"}}';
    expect(formatSendMessageResult(input)).toBe(
      'Agent "abb312eeaca6af02a" was stopped (completed); resumed it in the background with your message.',
    );
  });

  it("shows the uds send failure without the ListAgents instruction", () => {
    const input =
      '{"success":false,"message":"Failed to send to uds:/tmp/cc-socks/7559.sock: ENOENT: no such file or directory, lstat \'/tmp/cc-socks/7559.sock\' — the peer process may have restarted, so this socket path is stale. Call ListAgents to get the current address."}';
    expect(formatSendMessageResult(input)).toBe(
      "Failed to send to uds:/tmp/cc-socks/7559.sock: ENOENT: no such file or directory, lstat '/tmp/cc-socks/7559.sock'",
    );
  });

  it("shows a cross-session delivery with only the delivery state", () => {
    const input =
      '{"success":true,"message":"“Investigate market making” → crypto-agent-lab-de (another Claude session on this machine; in that session\'s inbox, not yet read by its Claude — a [Cross-session delivery notice] follows if that session holds it (usually a different permission mode) or refuses it)","msg_id":"8f1cf95c-8c97-45f1-8238-b5617fc77fe3"}';
    expect(formatSendMessageResult(input)).toBe(
      "“Investigate market making” → crypto-agent-lab-de (another session; in its inbox, not yet read)",
    );
  });

  it("shows a cross-session delivery to a uds address with only the delivery state", () => {
    const input =
      '{"success":true,"message":"“Reply: fix released” → uds:/tmp/cc-socks/7559.sock; in that session\'s inbox, not yet read by its Claude — a [Cross-session delivery notice] follows if that session holds it (usually a different permission mode) or refuses it","msg_id":"89c7b88a-4993-445b-a0d7-371ca9090ab4"}';
    expect(formatSendMessageResult(input)).toBe(
      "“Reply: fix released” → uds:/tmp/cc-socks/7559.sock (another session; in its inbox, not yet read)",
    );
  });

  it("shows an unreachable recipient without the ListAgents instruction", () => {
    const input =
      '{"success":false,"message":"No agent named \'crypto-agent-lab-de\' is reachable. Did you mean: crypto-agent-lab-6d?\\nUse ListAgents to see everyone you can message."}';
    expect(formatSendMessageResult(input)).toBe(
      "No agent named 'crypto-agent-lab-de' is reachable. Did you mean: crypto-agent-lab-6d?",
    );
  });

  it("shows a resume failure without the repeated phrase", () => {
    const input =
      '{"success":false,"message":"Agent \\"ad22d8716f1d39108\\" could not be resumed: This agent cannot be resumed: its worktree no longer exists, and the fallback directory is not covered by the session\'s isolation fences."}';
    expect(formatSendMessageResult(input)).toBe(
      'Agent "ad22d8716f1d39108" could not be resumed: its worktree no longer exists, and the fallback directory is not covered by the session\'s isolation fences.',
    );
  });

  it("keeps the repeated resume phrase when it is not at the start of the message", () => {
    const input =
      '{"success":false,"message":"Report: could not be resumed: This agent cannot be resumed: quoted text"}';
    expect(formatSendMessageResult(input)).toBe("Report: could not be resumed: This agent cannot be resumed: quoted text");
  });

  it("returns null for non-JSON or JSON followed by other text", () => {
    expect(formatSendMessageResult("plain text")).toBeNull();
    expect(formatSendMessageResult('{"success":true,"message":"Resumed agent."}\n[Subagent hand-back] report')).toBeNull();
    expect(formatSendMessageResult('{"success":false}')).toBeNull();
  });
});
