import { describe, expect, it } from "vitest";
import { summarizeScheduleWakeupResult } from "./scheduleWakeup";

const TAIL =
  "If you owe the user a status update this tick, write it now as ordinary response text; then end the turn — the harness re-invokes you when the wakeup fires or a task-notification arrives.";

describe("summarizeScheduleWakeupResult", () => {
  it("summarizes a scheduled wakeup", () => {
    expect(summarizeScheduleWakeupResult(`Next wakeup scheduled for 11:55:00 (in 3246s). ${TAIL}`)).toBe(
      "次の起床: 11:55:00（54分6秒後）",
    );
  });

  it("notes a clamped delay", () => {
    expect(
      summarizeScheduleWakeupResult(
        `Next wakeup scheduled for 09:01:00 (in 60s) (clamped to 60s from your requested value). ${TAIL}`,
      ),
    ).toBe("次の起床: 09:01:00（1分後）\n指定した待ち時間は上限・下限に合わせて調整されました");
  });

  it("formats hours", () => {
    expect(summarizeScheduleWakeupResult(`Next wakeup scheduled for 13:00:00 (in 3600s). ${TAIL}`)).toBe(
      "次の起床: 13:00:00（1時間後）",
    );
  });

  it("summarizes a stopped loop", () => {
    expect(
      summarizeScheduleWakeupResult(
        "Loop stopped — cancelled 1 pending wakeup(s); no further dynamic-loop wakeups scheduled. If you armed a Monitor for this loop, TaskStop it now. Then write the loop's outcome for the user as ordinary visible response text — and end the turn.",
      ),
    ).toBe("ループを停止しました（予約済みの起床 1 件を取り消し）");
  });

  it("summarizes a stopped loop with no pending wakeup", () => {
    expect(
      summarizeScheduleWakeupResult(
        "Loop stopped — any dynamic loop in this session is ended; there was no pending wakeup to cancel. If you are running a fixed-interval /loop (a recurring cron), it is NOT stopped by this call — cancel it with CronDelete. If you armed a Monitor for this loop, TaskStop it now. Then write the loop's outcome for the user as ordinary visible response text — and end the turn.",
      ),
    ).toBe("ループを停止しました（取り消す起床予約はありませんでした）\n固定間隔の /loop（cron）はこの操作では止まりません");
  });

  it("returns null for other text", () => {
    expect(summarizeScheduleWakeupResult("hello")).toBeNull();
    expect(summarizeScheduleWakeupResult("Next wakeup scheduled for tomorrow")).toBeNull();
  });
});
