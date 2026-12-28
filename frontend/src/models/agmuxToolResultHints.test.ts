import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";
import {
  stripArtifactResultHints,
  stripBrowserTabHints,
  stripLoopTaskNextHint,
  stripSearchSessionsHint,
  stripUserRequestOutcomeHints,
} from "./agmuxToolResultHints";

const ID = "612553e5f554ed6a31752b0134fcf904";

describe("stripArtifactResultHints", () => {
  it("keeps the facts of a publish result", () => {
    const real = `HTML を公開しました。\nartifact_id: ${ID}\nagmux 上の表示パス: /artifacts/${ID}\n公開時点の内容がコピーされています（元ファイルを後で変更しても反映されません）。内容を変更したいときは、元の HTML を編集してから artifact_id を指定して publish_artifact を再度呼んでください（同じ URL のまま差し替わります。~/.agmux/artifacts 配下は直接編集しないこと）。相対パスのアセット（画像・CSS・JS ファイル）は同梱されないため、HTML は自己完結（インライン、または https の CDN）にしてください。ユーザーにはブラウザ通知が送られました。\nデータファイル: a.json, b.md\nHTML からは const res = await agmuxData("<name>") で取得し、await res.text() / await res.json() で中身を読んでください（開くたびにディスク上の最新の内容が返ります）。直接の fetch("/artifacts/${ID}/data/<name>") は認証プロキシ越しだと失敗します。`;
    expect(stripArtifactResultHints(real)).toBe(
      `HTML を公開しました。\nartifact_id: ${ID}\nagmux 上の表示パス: /artifacts/${ID}\nデータファイル: a.json, b.md\nユーザーにはブラウザ通知が送られました。`,
    );
  });

  it("handles the older single-line form", () => {
    const real = `HTML を公開しました。agmux 上の表示パス: /artifacts/${ID}\n公開時点の内容がコピーされています（元ファイルを後で変更しても反映されません）。相対パスのアセット（画像・CSS・JS ファイル）は同梱されないため、HTML は自己完結（インライン、または https の CDN）にしてください。ユーザーにはブラウザ通知が送られました。`;
    expect(stripArtifactResultHints(real)).toBe(
      `HTML を公開しました。agmux 上の表示パス: /artifacts/${ID}\nユーザーにはブラウザ通知が送られました。`,
    );
  });

  it("keeps the facts of an update result", () => {
    const real = `HTML を更新しました（同じ URL のまま内容を差し替えました）。\nartifact_id: ${ID}\nagmux 上の表示パス: /artifacts/${ID}\n開いている画面は自動で再読み込みされ、ユーザーにはブラウザ通知が送られました。再度更新するときも artifact_id を指定してください。\nデータファイルの登録を解除しました。`;
    expect(stripArtifactResultHints(real)).toBe(
      `HTML を更新しました（同じ URL のまま内容を差し替えました）。\nartifact_id: ${ID}\nagmux 上の表示パス: /artifacts/${ID}\nデータファイルの登録を解除しました。\nユーザーにはブラウザ通知が送られました。`,
    );
  });

  it("leaves other text unchanged", () => {
    const quoted = `grep result: HTML を公開しました。\nartifact_id: ${ID}\n再度呼んでください`;
    expect(stripArtifactResultHints(quoted)).toBe(quoted);
  });
});

describe("stripBrowserTabHints", () => {
  const info =
    "ユーザーのログイン状態を共有した Chrome に接続できます（新しいタブを割り当てました）。\n\nこのセッション専用タブの接続情報:\n- ターゲットID: 29C5339F715C26A98B237B52A6177A9C\n- CDP エンドポイント（このセッション専用。自分のタブだけが見える）: ws://127.0.0.1:4321/x\n- agent-browser セッション名: agmux-abc";
  it("keeps only the connection info", () => {
    const real = `${info}\n\nagent-browser のコマンドは、毎回必ず次の形式で実行してください（--session と --cdp を省略しない）:\n\n  agent-browser --session agmux-abc --cdp ws://127.0.0.1:4321/x <command> [args]\n\n注意:\n- 通常の Web 閲覧にはこのブラウザを使わず、agent-browser を単独で使ってください。\n`;
    expect(stripBrowserTabHints(real)).toBe(info);
  });
  it("leaves other text unchanged", () => {
    expect(stripBrowserTabHints("Error: API error 500")).toBe("Error: API error 500");
  });
});

describe("stripUserRequestOutcomeHints", () => {
  it.each([
    [
      "[COMPLETED] ユーザーが「ログイン完了」を押しました。ただし agmux はログインの成否を検証していません。自分のタブで対象ページを開き直し、ログインページにリダイレクトされないことを確認してから作業を再開してください。",
      "[COMPLETED] ユーザーが「ログイン完了」を押しました。",
    ],
    [
      "[CANCELLED] ユーザーがログインを行わずキャンセルしました。ログインは完了していません。ログインが必要な作業は中断し、必要なら escalate でユーザーに今後の方針を確認してください。",
      "[CANCELLED] ユーザーがログインを行わずキャンセルしました。",
    ],
    [
      "[TIMED OUT] ユーザーは時間内に応答しませんでした。ユーザーが途中まで操作した可能性があるので、同じタブで snapshot を取り直して現在の状態を確認してから判断してください。",
      "[TIMED OUT] ユーザーは時間内に応答しませんでした。",
    ],
    [
      "[COMPLETED] ユーザーが「完了」を押しました。同じタブ（同じ agent-browser の --session と --cdp）で作業を続けてください。",
      "[COMPLETED] ユーザーが「完了」を押しました。",
    ],
    [
      "[CANCELLED] ユーザーがシークレット BITBANK_API_KEY の登録をキャンセルしました。このシークレットが必要な作業は中断し、必要なら escalate でユーザーに今後の方針を確認してください。",
      "[CANCELLED] ユーザーがシークレット BITBANK_API_KEY の登録をキャンセルしました。",
    ],
    [
      "BITBANK_API_SECRET を保存しました（agmux secret exec --env BITBANK_API_SECRET -- <cmd> で利用できます）。値はあなたには渡されません。値を表示・出力しようとしないでください。",
      "BITBANK_API_SECRET を保存しました（agmux secret exec --env BITBANK_API_SECRET -- <cmd> で利用できます）。",
    ],
  ])("keeps the first sentence of %s", (real, want) => {
    expect(stripUserRequestOutcomeHints(real)).toBe(want);
  });

  it.each([
    [
      "[CANCELLED] ユーザーがログインをキャンセルし、次のメッセージを残しました: 今は不要。後でやる\n\nログインは完了していません。ユーザーのメッセージに従って対応を決めてください（判断に迷う場合は escalate でユーザーに確認してください）。",
      "[CANCELLED] ユーザーがログインをキャンセルし、次のメッセージを残しました: 今は不要。後でやる",
    ],
    [
      "[CANCELLED] ユーザーが引き継ぎをキャンセルし、次のメッセージを残しました: 1行目\n\n2行目\n\nユーザーに任せた操作は完了していません。ユーザーのメッセージに従って対応を決めてください。作業を続ける場合は、同じタブで snapshot を取り直して状態を確認してから操作してください。",
      "[CANCELLED] ユーザーが引き継ぎをキャンセルし、次のメッセージを残しました: 1行目\n\n2行目",
    ],
    [
      "[CANCELLED] ユーザーがシークレット X_KEY の登録をキャンセルし、次のメッセージを残しました: 別のキーを使って\n\nシークレットは登録されていません。登録済みとは想定せず、ユーザーのメッセージに従って対応を決めてください。",
      "[CANCELLED] ユーザーがシークレット X_KEY の登録をキャンセルし、次のメッセージを残しました: 別のキーを使って",
    ],
  ])("keeps the user's message of a cancel with a message: %s", (real, want) => {
    expect(stripUserRequestOutcomeHints(real)).toBe(want);
  });

  it("does not cut a cancel message without the known instructions", () => {
    const real = "[CANCELLED] ユーザーがログインをキャンセルし、次のメッセージを残しました: 今は不要。後でやる";
    expect(stripUserRequestOutcomeHints(real)).toBe(real);
  });

  it("leaves the user's free-form response and other text unchanged", () => {
    const responded = "[RESPONDED] ユーザーから次の応答がありました（ログイン完了とは限りません）: 後でやる。今は止めて";
    expect(stripUserRequestOutcomeHints(responded)).toBe(responded);
    const multi = "[COMPLETED] ユーザーが押しました。\nline2";
    expect(stripUserRequestOutcomeHints(multi)).toBe(multi);
  });
});

describe("stripLoopTaskNextHint", () => {
  it("drops the trailing reminder", () => {
    const body = "task_id: 475\ntitle: t\nbody:\nb";
    expect(stripLoopTaskNextHint(`${body}\n\n作業が終わったら loop_task_done(task_id, status, result) で報告してください。`)).toBe(body);
  });
  it("leaves other text unchanged", () => {
    expect(stripLoopTaskNextHint("残タスクはありません。")).toBe("残タスクはありません。");
  });
});

describe("agmux MCP tool_result", () => {
  it("shows the result without agent instructions", () => {
    const groups = mergeStreamEntries([
      {
        type: "assistant",
        message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "mcp__agmux__request_secret", input: {} }] },
      },
      {
        type: "user",
        message: {
          role: "user",
          content: [
            {
              type: "tool_result",
              tool_use_id: "t1",
              content: [{ type: "text", text: "X を保存しました（agmux secret exec --env X -- <cmd> で利用できます）。値はあなたには渡されません。値を表示・出力しようとしないでください。" }],
            },
          ],
        },
      },
    ] as unknown as StreamEntry[]);
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: "X を保存しました（agmux secret exec --env X -- <cmd> で利用できます）。" });
  });
});

describe("stripSearchSessionsHint", () => {
  const list = "「foo」の検索結果 1 件（新しい順）:\n\n- [user] s (session_id: abc, /p, 2026-12-22)\n  foo bar\n";
  const hint = "\nセッションの詳細は `agmux session history <session_id>` で読めます。";
  const indexing = "\n（注: 索引を作成中のため、結果が不完全な可能性があります）";
  it("drops the trailing history hint", () => {
    expect(stripSearchSessionsHint(list + hint)).toBe(list.trimEnd());
  });
  it("keeps the indexing note", () => {
    expect(stripSearchSessionsHint(list + hint + indexing)).toBe(list.trimEnd() + indexing);
  });
  it("leaves the no-result message and other text alone", () => {
    expect(stripSearchSessionsHint("「foo」に一致するメッセージはありませんでした。")).toBe("「foo」に一致するメッセージはありませんでした。");
    expect(stripSearchSessionsHint("quoted" + hint)).toBe("quoted" + hint);
  });
});
