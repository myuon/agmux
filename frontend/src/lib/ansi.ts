// Matches ANSI escape sequences: CSI (ESC [ ... final byte), OSC (ESC ] ... BEL/ST),
// and other two-byte ESC sequences. Covers SGR color codes like ESC[31m.
// eslint-disable-next-line no-control-regex
const ANSI_RE = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g;

/** Remove ANSI escape sequences (colors, cursor movement, hyperlinks) from terminal output. */
export function stripAnsi(text: string): string {
  if (!text.includes("\x1b")) return text;
  return text.replace(ANSI_RE, "");
}
