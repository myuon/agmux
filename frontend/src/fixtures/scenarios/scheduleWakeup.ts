// ScheduleWakeup results carry model-facing instructions (based on real stream data)
export const scheduleWakeupLines = [
  {
    type: "user",
    message: { role: "user", content: "/loop CI の結果を見張って" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_wake_1",
          name: "ScheduleWakeup",
          input: { delaySeconds: 3246, reason: "CI の完了待ち", prompt: "/loop CI の結果を見張って", noop: true },
        },
      ],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wake_1",
          content:
            "Next wakeup scheduled for 11:55:00 (in 3246s). If you owe the user a status update this tick, write it now as ordinary response text; then end the turn — the harness re-invokes you when the wakeup fires or a task-notification arrives.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_wake_2", name: "ScheduleWakeup", input: { stop: true } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wake_2",
          content:
            "Loop stopped — cancelled 1 pending wakeup(s); no further dynamic-loop wakeups scheduled. If you armed a Monitor for this loop, TaskStop it now. Then write the loop's outcome for the user as ordinary visible response text — and end the turn.",
        },
      ],
    },
  },
];
