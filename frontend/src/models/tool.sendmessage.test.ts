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

  it("returns null for non-JSON or JSON followed by other text", () => {
    expect(formatSendMessageResult("plain text")).toBeNull();
    expect(formatSendMessageResult('{"success":true,"message":"Resumed agent."}\n[Subagent hand-back] report')).toBeNull();
    expect(formatSendMessageResult('{"success":false}')).toBeNull();
  });
});
