const SCHEDULED_RE =
  /^Next wakeup scheduled for (\d{1,2}:\d{2}(?::\d{2})?) \(in (\d+)s\)( \(clamped to \d+s from your requested value\))?\. If you owe the user a status update/;
const STOPPED_RE = /^Loop stopped — cancelled (\d+) pending wakeup\(s\); no further dynamic-loop wakeups scheduled\./;

function formatDuration(totalSec: number): string {
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  if (h > 0) return m > 0 ? `${h}時間${m}分` : `${h}時間`;
  if (m > 0) return s > 0 ? `${m}分${s}秒` : `${m}分`;
  return `${s}秒`;
}

/**
 * Summarize the model-facing text Claude Code returns from ScheduleWakeup
 * (instructions such as "write it now as ordinary response text; then end the
 * turn"). Returns null for any other text so it is shown as-is.
 */
export function summarizeScheduleWakeupResult(result: string): string | null {
  const text = result.trim();
  const scheduled = text.match(SCHEDULED_RE);
  if (scheduled) {
    const [, at, sec, clamped] = scheduled;
    const line = `次の起床: ${at}（${formatDuration(Number(sec))}後）`;
    return clamped ? `${line}\n指定した待ち時間は上限・下限に合わせて調整されました` : line;
  }
  const stopped = text.match(STOPPED_RE);
  if (stopped) {
    return `ループを停止しました（予約済みの起床 ${stopped[1]} 件を取り消し）`;
  }
  return null;
}
