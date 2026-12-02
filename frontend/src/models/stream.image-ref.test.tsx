import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { mergeStreamEntries, streamImageFromSource, streamImageSrc, type StreamEntry } from "./stream";
import { StreamDisplayItemView } from "../components/session/StreamDisplayItemView";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];
const URL1 = "/api/sessions/s1/stream/image/3-0123456789abcdef0123456789abcdef";

function allItems(lines: unknown[]) {
  return mergeStreamEntries(asEntries(lines)).flatMap((g) => g.items);
}

describe("stream image refs", () => {
  it("parses the agmux_ref source into a URL image", () => {
    expect(streamImageFromSource({ type: "agmux_ref", media_type: "image/png", url: URL1 }))
      .toEqual({ mediaType: "image/png", data: "", url: URL1 });
    expect(streamImageSrc({ mediaType: "image/png", data: "", url: URL1 })).toBe(URL1);
  });

  it("keeps inline base64 working", () => {
    const img = streamImageFromSource({ type: "base64", media_type: "image/png", data: "iVBORw0=" });
    expect(img).toEqual({ mediaType: "image/png", data: "iVBORw0=" });
    expect(streamImageSrc(img)).toBe("data:image/png;base64,iVBORw0=");
  });

  it("carries ref images of tool results to the tool call", () => {
    const items = allItems([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_1", name: "mcp__browser__screenshot", input: {} }] }, parent_tool_use_id: null },
      {
        type: "user",
        message: {
          role: "user",
          content: [{
            type: "tool_result",
            tool_use_id: "toolu_1",
            content: [
              { type: "text", text: "captured" },
              { type: "image", source: { type: "agmux_ref", media_type: "image/png", url: URL1 } },
            ],
          }],
        },
        parent_tool_use_id: null,
      },
    ]);
    const call = items.find((i) => i.kind === "tool_call");
    expect(call).toMatchObject({ result: "captured", resultImages: [{ mediaType: "image/png", url: URL1 }] });
  });

  it("renders a user-attached ref image as a lazy <img src=url>", () => {
    const items = allItems([
      {
        type: "user",
        message: {
          role: "user",
          content: [
            { type: "text", text: "look" },
            { type: "image", source: { type: "agmux_ref", media_type: "image/jpeg", url: URL1 } },
          ],
        },
      },
    ]);
    const image = items.find((i) => i.kind === "image");
    expect(image).toMatchObject({ kind: "image", mediaType: "image/jpeg", url: URL1 });
    const html = renderToStaticMarkup(<StreamDisplayItemView item={image!} />);
    expect(html).toContain(`src="${URL1}"`);
    expect(html).toContain(`loading="lazy"`);
  });

  it("renders an inline base64 image as a data URL", () => {
    const html = renderToStaticMarkup(
      <StreamDisplayItemView item={{ kind: "image", mediaType: "image/png", data: "iVBORw0=" }} />,
    );
    expect(html).toContain(`src="data:image/png;base64,iVBORw0="`);
  });
});
