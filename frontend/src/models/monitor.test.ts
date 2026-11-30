import { describe, expect, it } from "vitest";
import { summarizeMonitorResult } from "./monitor";

const TAIL =
  "You will be notified on each event. Keep working — do not poll or sleep. Events may arrive while you are waiting for the user — an event is not their reply.";

describe("summarizeMonitorResult", () => {
  it("summarizes a started monitor with expiry", () => {
    expect(
      summarizeMonitorResult(
        `Monitor started (task bz4wif121, expires in 8m 20s unless the source ends first; you get one notice at expiry — re-arm if you still need the watch). ${TAIL}`,
      ),
    ).toBe("監視を開始しました（タスク bz4wif121、8m 20s で期限切れ）");
  });

  it("handles other expiry values", () => {
    expect(
      summarizeMonitorResult(`Monitor started (task abc, expires in 30m unless the source ends first; x). ${TAIL}`),
    ).toBe("監視を開始しました（タスク abc、30m で期限切れ）");
  });

  it("works without expiry", () => {
    expect(summarizeMonitorResult(`Monitor started (task bz4wif121). ${TAIL}`)).toBe(
      "監視を開始しました（タスク bz4wif121）",
    );
  });

  it("returns null for other text", () => {
    expect(summarizeMonitorResult("hello")).toBeNull();
    expect(summarizeMonitorResult("Monitor stopped")).toBeNull();
  });
});
