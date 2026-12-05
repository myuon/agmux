// When the user rejects a tool use, Claude Code returns a fixed model-facing text:
// "The user doesn't want to proceed with this tool use. The tool use was rejected (...).
//  STOP what you are doing and wait ..." or "... To tell you how to proceed, the user said:\n<reason>",
// optionally followed by a "Note: The user's next message may contain ..." paragraph.
// Show a short message and keep the user's own words. Other variants (e.g. the one with
// "Correction to the text above: this call was stopped while running") are left unchanged,
// because there the tool may actually have run.
const REJECTED_RE =
  /^The user doesn't want to proceed with this tool use\. The tool use was rejected \(eg\. if it was a file edit, the new_string was NOT written to the file\)\.(?: STOP what you are doing and wait for the user to tell you how to proceed\.| To tell you how to proceed, the user said:\n([\s\S]*))?$/;
const MEMORY_NOTE_RE =
  /\n\nNote: The user's next message may contain a correction or preference\. Pay close attention — if they explain what went wrong or how they'd prefer you to work, consider saving that to memory for future sessions\.\s*$/;

export function rewriteToolRejectedMessage(result: string): string {
  const m = result.replace(MEMORY_NOTE_RE, "").trimEnd().match(REJECTED_RE);
  if (!m) return result;
  const reason = m[1]?.trim();
  return reason ? `ユーザーがツールの実行を拒否しました:\n${reason}` : "ユーザーがツールの実行を拒否しました";
}
