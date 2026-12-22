import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { remarkBrTag } from "./remarkBrTag";

const render = (text: string) =>
  renderToStaticMarkup(<Markdown remarkPlugins={[remarkGfm, remarkBrTag]}>{text}</Markdown>);

describe("remarkBrTag", () => {
  it("drops a standalone block-level <br>", () => {
    const html = render("<br>");
    expect(html).not.toContain("&lt;br");
  });
  it("drops trailing spacer <br> blocks", () => {
    const html = render("本文です。\n\n<br>\n\n<br>");
    expect(html).toBe("<p>本文です。</p>");
  });
  it("turns inline <br> into a line break", () => {
    expect(render("a<br>b<br/>c<BR />d").replace(/\n/g, "")).toBe("<p>a<br/>b<br/>c<br/>d</p>");
  });
  it("turns <br> in table cells into a line break", () => {
    const html = render("| h |\n| - |\n| x<br>y |");
    expect(html.replace(/\n/g, "")).toContain("<td>x<br/>y</td>");
  });
  it("keeps <br> inside code", () => {
    expect(render("`<br>`")).toContain("<code>&lt;br&gt;</code>");
    expect(render("```\n<br>\n```")).toContain("&lt;br&gt;");
  });
});
