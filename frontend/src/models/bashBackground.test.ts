import { describe, expect, it } from "vitest";
import { summarizeBashBackgroundResult } from "./bashBackground";

const path = "/private/tmp/claude-501/-proj/sess/tasks/bj9u62vg2.output";

describe("summarizeBashBackgroundResult", () => {
  it("summarizes run_in_background launch", () => {
    const r = `Command running in background with ID: bj9u62vg2. Output is being written to: ${path}. You will be notified when it completes. To check interim output, use Read on that file path.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "",
      summary: `バックグラウンドで実行中\n完了すると通知されます`,
    });
  });

  it("includes the cwd note", () => {
    const r = `Command running in background with ID: bj9u62vg2. Output is being written to: ${path}. You will be notified when it completes. To check interim output, use Read on that file path.\nSession cwd remains /Users/me/proj; directory changes made by the backgrounded command do not apply to subsequent commands.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "",
      summary: `バックグラウンドで実行中\n完了すると通知されます\ncwd: /Users/me/proj（コマンド内のディレクトリ移動は以降に引き継がれません）`,
    });
  });

  it("summarizes a command moved to the background on timeout", () => {
    const r = `Command did not complete within its 590s timeout and was moved to the background (ID: bm44ja4hu). Output is being written to: ${path}. You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with TaskStop. No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes. To check interim output, use Read on that file path.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "",
      summary: `590秒でタイムアウトしたため、バックグラウンドに移しました\n完了すると通知されます（30分を超えると停止されます）`,
    });
  });

  it("summarizes a command moved to the background at the foreground maximum", () => {
    const r = `Command was moved to the background (ID: bk895zho7) after running for 600s, the maximum for a foreground command. Output is being written to: ${path}. You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified. It is running now: do not start a second copy while it runs. No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes. To check interim output, use Read on that file path.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "",
      summary: `フォアグラウンドの上限（600秒）に達したため、バックグラウンドに移しました\n完了すると通知されます（30分を超えると停止されます）`,
    });
  });

  it("keeps output printed before a command was moved at the foreground maximum", () => {
    const r = `[… earlier output omitted; full output: /tmp/x.txt]\ncnn_r1.pt\nlogs\nCommand was moved to the background (ID: b6ud3tsoo) after running for 600s, the maximum for a foreground command. Output is being written to: ${path}. You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified. It is running now: do not start a second copy while it runs. To check interim output, use Read on that file path.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "[… earlier output omitted; full output: /tmp/x.txt]\ncnn_r1.pt\nlogs",
      summary: `フォアグラウンドの上限（600秒）に達したため、バックグラウンドに移しました\n完了すると通知されます（30分を超えると停止されます）`,
    });
  });

  it("notes termination at the final response", () => {
    const r = `Command running in background with ID: abc. Output is being written to: ${path}. If it exits while you are still working you will be notified, but it is terminated when you give your final response and no notification can follow that — so do not end your turn to wait for it; if you need its result, wait for it before giving your final response. To check interim output, use Read on that file path.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "",
      summary: `バックグラウンドで実行中\n最終応答までに終わらなければ打ち切られます`,
    });
  });

  it("keeps output printed before a command was moved to the background", () => {
    const r = `== live\nfills 38 orders 5620\n== live_sol\nCommand did not complete within its 120s timeout and was moved to the background (ID: bx21ebvm5). Output is being written to: ${path}. You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with TaskStop. To check interim output, use Read on that file path.\nSession cwd remains /Users/me/proj; directory changes made by the backgrounded command do not apply to subsequent commands.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "== live\nfills 38 orders 5620\n== live_sol",
      summary: `120秒でタイムアウトしたため、バックグラウンドに移しました\n完了すると通知されます（30分を超えると停止されます）\ncwd: /Users/me/proj（コマンド内のディレクトリ移動は以降に引き継がれません）`,
    });
  });

  it("replaces the leading earlier-output-omitted note", () => {
    const r = `[… earlier output omitted; full output: ${path}]\n25:- line a\n35:- line b\nCommand did not complete within its 120s timeout and was moved to the background (ID: bx21ebvm5). Output is being written to: ${path}. You will be notified when it completes. If it is still running after 30m in the background, it will be stopped and you will be notified. It is running now: do not start a second copy while it runs. To check interim output, use Read on that file path.\nSession cwd remains /Users/me/proj; directory changes made by the backgrounded command do not apply to subsequent commands.`;
    expect(summarizeBashBackgroundResult(r)).toEqual({
      output: "…（それより前の出力は省略されています）\n25:- line a\n35:- line b",
      summary: `120秒でタイムアウトしたため、バックグラウンドに移しました\n完了すると通知されます（30分を超えると停止されます）\ncwd: /Users/me/proj（コマンド内のディレクトリ移動は以降に引き継がれません）`,
    });
  });

  it("returns null for other text", () => {
    expect(summarizeBashBackgroundResult("hello\nworld")).toBeNull();
    expect(summarizeBashBackgroundResult("echo Command running in background with ID: x.")).toBeNull();
    // The sentence quoted in the middle of command output is left as-is.
    expect(
      summarizeBashBackgroundResult(
        `log line\nCommand did not complete within its 120s timeout and was moved to the background (ID: b1). Output is being written to: ${path}.\nmore output`,
      ),
    ).toBeNull();
    expect(
      summarizeBashBackgroundResult(
        `log line\nCommand was moved to the background (ID: b1) after running for 600s, the maximum for a foreground command. Output is being written to: ${path}.\nmore output`,
      ),
    ).toBeNull();
    expect(
      summarizeBashBackgroundResult(`log line\nCommand running in background with ID: b1. Output is being written to: ${path}.`),
    ).toBeNull();
  });
});
