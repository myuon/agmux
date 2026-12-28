import { describe, expect, it } from "vitest";
import { worktreeIsolationLines } from "../fixtures/scenarios/worktreeIsolation";
import { mergeStreamEntries, type StreamEntry } from "./stream";
import { stripWorktreeIsolationHint } from "./worktreeIsolationHint";

const WT = "/Users/example/repo/.claude/worktrees/agent-a1b2c3";
const refusal = (reason: string) =>
  `This agent is isolated in the worktree ${WT}, but this command ${reason}. Refusing to run it — a worktree-isolated agent's git operations must target its own worktree.`;

describe("stripWorktreeIsolationHint", () => {
  it.each([
    ["is too complex to verify that it stays inside the worktree", `Split it into plain, separate commands and run them from ${WT}.`],
    ["feeds python text naming git in a plain command, which cannot be shown to stay inside the worktree", `Run the plain command from ${WT}.`],
    ["redirects git to the shared checkout via -C", `Run the equivalent from ${WT} without the redirect.`],
    ["runs a string through eval, which can't be verified to stay inside the worktree", `Run git directly with literal arguments from ${WT}.`],
    [
      "gives worktree add a path that can't be verified before it runs (.claude/worktrees/fix-x), and git may write there",
      `Spell out a path under ${WT} or a scratch directory in full, with no variable, command output, glob, \`~\`, device or \`..\`.`,
    ],
  ])("keeps the reason and drops the instruction: %s", (reason, hint) => {
    expect(stripWorktreeIsolationHint(`${refusal(reason)} ${hint}`)).toBe(refusal(reason));
  });

  it("handles a worktree-isolated session", () => {
    const sessionRefusal = `This session is isolated in the worktree ${WT}, but this command names git in a form too complex to verify that it stays inside the worktree. Refusing to run it — a worktree-isolated session's git operations must target its own worktree.`;
    expect(stripWorktreeIsolationHint(`${sessionRefusal} Split it into plain, separate commands and run them from ${WT}.`)).toBe(sessionRefusal);
  });

  it("handles a worktree-isolated session", () => {
    const sessionRefusal = `This session is isolated in the worktree ${WT}, but this command names git in a form too complex to verify that it stays inside the worktree. Refusing to run it — a worktree-isolated session's git operations must target its own worktree.`;
    expect(stripWorktreeIsolationHint(`${sessionRefusal} Split it into plain, separate commands and run them from ${WT}.`)).toBe(sessionRefusal);
  });

  it("leaves other text unchanged", () => {
    const known = `${refusal("is too complex")} Run the plain command from ${WT}.`;
    for (const text of ["ok", refusal("is too complex"), `${refusal("is too complex")} Something new.`, `log: ${known}`, `${known}\nmore output`]) {
      expect(stripWorktreeIsolationHint(text)).toBe(text);
    }
  });

  it("is applied to tool results by mergeStreamEntries", () => {
    const items = mergeStreamEntries(worktreeIsolationLines as unknown as StreamEntry[]).flatMap((g) => g.items);
    expect(items.find((i) => i.kind === "tool_call")).toMatchObject({
      isError: true,
      result: refusal("names git in a form too complex to verify that it stays inside the worktree"),
    });
  });
});
