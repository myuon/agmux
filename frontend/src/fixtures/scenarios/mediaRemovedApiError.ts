// Synthetic assistant text Claude Code emits when the API drops an image it
// could not process (based on real stream data). The trailing instruction to
// the model is hidden in the UI.
export const mediaRemovedApiErrorLines = [
  {
    type: "user",
    message: { role: "user", content: "スクリーンショットを確認して" },
  },
  {
    type: "assistant",
    message: {
      model: "<synthetic>",
      role: "assistant",
      content: [
        {
          type: "text",
          text: "API Error: an image in the conversation could not be processed and was removed. Re-read the file with a different approach if you still need it.",
        },
      ],
    },
    error: "invalid_request",
    is_api_error_message: true,
    api_error: "media_removed",
    api_error_params: { media: "image", media_reason: "unprocessable" },
  },
];
