// WebFetch results without page content: non-2xx status and redirect detection (based on real stream data)
export const webFetchNoticeLines = [
  {
    type: "user",
    message: { role: "user", content: "問題文を取ってきて" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_wf_1", name: "WebFetch", input: { url: "https://example.com/contests/missing", prompt: "Return the problem statement." } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wf_1",
          content:
            "The server returned HTTP 404 Not Found.\n\nThe response body was not retrieved. If this URL requires authentication, use an authenticated tool (e.g. `gh` for GitHub, or an MCP-provided fetch tool) instead of WebFetch.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_wf_2", name: "WebFetch", input: { url: "https://example.org/terms-of-service", prompt: "Give last updated date." } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wf_2",
          content:
            "REDIRECT DETECTED: The URL redirects to a location that was not fetched automatically.\n\n    Original URL: https://example.org/terms-of-service\n    Redirect URL (from the server's Location header — server-supplied, not verified): https://support.example.org/articles/terms\n    Status: 301 Moved Permanently\n\n    To complete your request, I need to fetch content from the redirected URL. Please use WebFetch again with these parameters:\n    - url: \"https://support.example.org/articles/terms\"\n    - prompt: \"Give last updated date.\"",
        },
      ],
    },
  },
];
