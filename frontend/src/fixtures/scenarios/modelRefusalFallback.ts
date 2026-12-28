// Based on a real stream: the classifiers refused the request and the CLI switched models
export const modelRefusalFallbackLines = [
  {
    "type": "assistant",
    "message": {
      "model": "claude-opus-5-6",
      "id": "msg_refusal_1",
      "type": "message",
      "role": "assistant",
      "content": [
        {
          "type": "text",
          "text": "公開データの調査が終わりました。中身を確認します。"
        }
      ]
    },
    "parent_tool_use_id": null,
    "session_id": "00000000-0000-0000-0000-000000000040",
    "uuid": "00000000-0000-0000-0000-000000000401"
  },
  {
    "type": "system",
    "subtype": "model_refusal_fallback",
    "trigger": "refusal",
    "direction": "retry",
    "scope": "session",
    "original_model": "claude-opus-5-6",
    "fallback_model": "claude-opus-5-5",
    "api_refusal_category": "frontier_llm",
    "api_refusal_explanation": "This request was blocked by our safety classifiers, as our systems flagged that it may involve work that could speed up frontier AI development. To learn more, see https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback.",
    "retracted_message_uuids": [
      "00000000-0000-0000-0000-000000000401"
    ],
    "session_id": "00000000-0000-0000-0000-000000000040",
    "uuid": "00000000-0000-0000-0000-000000000402"
  },
  {
    "type": "assistant",
    "message": {
      "model": "claude-opus-5-5",
      "id": "msg_refusal_2",
      "type": "message",
      "role": "assistant",
      "content": [
        {
          "type": "text",
          "text": "調査結果をもとに、データの中身を見ていきます。"
        }
      ]
    },
    "parent_tool_use_id": null,
    "session_id": "00000000-0000-0000-0000-000000000040",
    "uuid": "00000000-0000-0000-0000-000000000403"
  }
];
