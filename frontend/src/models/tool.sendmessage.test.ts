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

  it("returns null for non-JSON or JSON followed by other text", () => {
    expect(formatSendMessageResult("plain text")).toBeNull();
    expect(formatSendMessageResult('{"success":true,"message":"Resumed agent."}\n[Subagent hand-back] report')).toBeNull();
    expect(formatSendMessageResult('{"success":false}')).toBeNull();
  });
});
