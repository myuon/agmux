// Models sometimes write a raw `<br>` in Markdown (often in table cells or as
// a spacer line). react-markdown does not render raw HTML, so it showed up as
// the literal text "<br>". This plugin turns a standalone `<br>` HTML node
// into a Markdown line break (inline) or drops it (block level, where it only
// served as a spacer). `<br>` inside code / inline code is not an `html` node
// and is left untouched.

type MdNode = { type: string; value?: string; children?: MdNode[] };

const BR_RE = /^<br\s*\/?>$/i;
const PHRASING_PARENTS = new Set([
  "paragraph",
  "heading",
  "tableCell",
  "emphasis",
  "strong",
  "delete",
  "link",
  "linkReference",
]);

function transform(node: MdNode) {
  if (!node.children) return;
  const inline = PHRASING_PARENTS.has(node.type);
  const next: MdNode[] = [];
  for (const child of node.children) {
    if (child.type === "html" && BR_RE.test((child.value ?? "").trim())) {
      if (inline) next.push({ type: "break" });
      continue;
    }
    transform(child);
    next.push(child);
  }
  node.children = next;
}

export function remarkBrTag() {
  return (tree: MdNode) => transform(tree);
}
