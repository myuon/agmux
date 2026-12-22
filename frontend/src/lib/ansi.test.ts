import { describe, expect, it } from "vitest";
import { stripAnsi } from "./ansi";

describe("stripAnsi", () => {
  it("removes SGR color codes", () => {
    const input = "\x1b[31m✘ \x1b[41;31m[\x1b[41;97mERROR\x1b[41;31m]\x1b[0m \x1b[1mA request failed\x1b[0m";
    expect(stripAnsi(input)).toBe("✘ [ERROR] A request failed");
  });
  it("removes OSC hyperlinks and cursor control", () => {
    expect(stripAnsi("\x1b]8;;https://example.com\x07link\x1b]8;;\x07")).toBe("link");
    expect(stripAnsi("a\x1b[2K\x1b[1Gb")).toBe("ab");
  });
  it("leaves plain text untouched", () => {
    expect(stripAnsi("plain [31m text")).toBe("plain [31m text");
  });
});
