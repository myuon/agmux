import { describe, expect, it } from "vitest";
import { toolDescription } from "./tool";

describe("toolDescription", () => {
  it("uses the basename of file_path for Write", () => {
    expect(toolDescription("Write", { file_path: "/tmp/a/b.md", content: "x" })).toBe("b.md");
  });

  it("accepts the path / file_text aliases for Write", () => {
    expect(toolDescription("Write", { path: "/tmp/speed_inventory.md", file_text: "# x" })).toBe("speed_inventory.md");
  });

  it("accepts the path alias for Read and Edit", () => {
    expect(toolDescription("Read", { path: "/tmp/r.ts" })).toBe("r.ts");
    expect(toolDescription("Edit", { path: "/tmp/e.ts" })).toBe("e.ts");
  });

  it("returns null when no string path is given", () => {
    expect(toolDescription("Write", { file_text: "x" })).toBeNull();
    expect(toolDescription("Write", { path: 1 })).toBeNull();
  });
});
