import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteWebFetchNotice, type StreamEntry } from "./stream";
import { webFetchNoticeLines } from "../fixtures/scenarios/webFetchNotice";

const NO_BODY =
  "The server returned HTTP 404 Not Found.\n\nThe response body was not retrieved. If this URL requires authentication, use an authenticated tool (e.g. `gh` for GitHub, or an MCP-provided fetch tool) instead of WebFetch.";
const REDIRECT =
  "REDIRECT DETECTED: The URL redirects to a location that was not fetched automatically.\n\n    Original URL: https://a.example/x\n    Redirect URL (from the server's Location header — server-supplied, not verified): https://b.example/y\n    Status: 301 Moved Permanently\n\n    To complete your request, I need to fetch content from the redirected URL. Please use WebFetch again with these parameters:\n    - url: \"https://b.example/y\"\n    - prompt: \"multi\nline prompt\"";

describe("rewriteWebFetchNotice", () => {
  it("keeps the status of a body-less response", () => {
    expect(rewriteWebFetchNotice(NO_BODY)).toBe("HTTP 404 Not Found（本文は取得していません）");
    expect(rewriteWebFetchNotice(NO_BODY.replace("404 Not Found", "403 Forbidden"))).toBe("HTTP 403 Forbidden（本文は取得していません）");
  });

  it("keeps the Retry-After line of a body-less response", () => {
    const withRetry = NO_BODY.replace("404 Not Found.\n", "503 Service Unavailable.\nRetry-After: 5\n");
    expect(rewriteWebFetchNotice(withRetry)).toBe("HTTP 503 Service Unavailable（本文は取得していません、Retry-After: 5）");
    const tooMany = NO_BODY.replace("404 Not Found.\n", "429 Too Many Requests.\nRetry-After: 2\n");
    expect(rewriteWebFetchNotice(tooMany)).toBe("HTTP 429 Too Many Requests（本文は取得していません、Retry-After: 2）");
  });

  it("keeps status and both URLs of a redirect", () => {
    expect(rewriteWebFetchNotice(REDIRECT)).toBe(
      "リダイレクトのため取得していません（301 Moved Permanently）\n元の URL: https://a.example/x\nリダイレクト先: https://b.example/y",
    );
  });

  it("leaves other text unchanged", () => {
    expect(rewriteWebFetchNotice("ok")).toBe("ok");
    expect(rewriteWebFetchNotice(`page body\n${NO_BODY}`)).toBe(`page body\n${NO_BODY}`);
    expect(rewriteWebFetchNotice("REDIRECT DETECTED: something else")).toBe("REDIRECT DETECTED: something else");
  });
});

describe("WebFetch notice in tool_result", () => {
  it("rewrites results when merging stream entries", () => {
    const groups = mergeStreamEntries(webFetchNoticeLines as unknown as StreamEntry[]);
    const results = groups.flatMap((g) => g.items).filter((i) => i.kind === "tool_call").map((i) => (i as { result?: string }).result);
    expect(results).toEqual([
      "HTTP 404 Not Found（本文は取得していません）",
      "リダイレクトのため取得していません（301 Moved Permanently）\n元の URL: https://example.org/terms-of-service\nリダイレクト先: https://support.example.org/articles/terms",
    ]);
  });
});
