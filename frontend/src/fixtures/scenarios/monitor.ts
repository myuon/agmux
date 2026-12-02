// Monitor start results carry model-facing instructions (based on real stream data)
export const monitorLines = [
  {
    type: "user",
    message: { role: "user", content: "CI のログを監視して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_monitor_1",
          name: "Monitor",
          input: { command: "tail -f ci.log", description: "CI ログの監視", timeout_ms: 500000 },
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
          tool_use_id: "toolu_monitor_1",
          content:
            "Monitor started (task bz4wif121, expires in 8m 20s unless the source ends first; you get one notice at expiry — re-arm if you still need the watch). You will be notified on each event. Keep working — do not poll or sleep. Events may arrive while you are waiting for the user — an event is not their reply.",
        },
      ],
    },
  },
];
