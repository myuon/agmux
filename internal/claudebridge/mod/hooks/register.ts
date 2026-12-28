// agmux claude_bridge mod (experimental). Written out by agmux and loaded
// through CLAUDE_CODE_PLUGIN_DIRS into the claude processes agmux starts.
// It reports the main loop's session/turn lifecycle and the live context size
// to agmux, which records them next to its own stream-based estimate.
// Every failure is swallowed: the mod must never get in the way of a turn.
import type { Register, EngineInterface } from 'claude-code'

type $T = EngineInterface

async function post($: $T, kind: string, extra: Record<string, unknown> = {}): Promise<void> {
  try {
    const url = (await $.env.get('AGMUX_BRIDGE_URL')) ?? ''
    if (!url) return
    const token = (await $.env.get('AGMUX_BRIDGE_TOKEN')) ?? ''
    let context: unknown = undefined
    try {
      const c = (await $.session.usage()).context
      context = { tokens: c.tokens, window: c.window, percent: c.percent }
    } catch (err) {
      context = { error: String(err) }
    }
    const at = await $.clock.now()
    await $.http.fetch(url, {
      method: 'POST',
      headers: { 'content-type': 'application/json', 'x-agmux-bridge-token': token },
      body: JSON.stringify({ kind, at, context, ...extra }),
      timeoutMs: 2000,
    })
  } catch {
    // agmux unreachable or rejected the event: ignore.
  }
}

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    const r = await next(e)
    await post($, 'session.start')
    return r
  })
  on('turn.start', async ($, e, next) => {
    // Only the main loop: subagent turns carry agentId.
    if (e.agentId === undefined) await post($, 'turn.start', { turnId: e.turnId })
    return next(e)
  })
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    if (e.agentId === undefined) {
      await post($, 'turn.complete', {
        turnId: e.turnId,
        durationMs: e.durationMs,
        isAborted: e.isAborted,
        reason: e.reason,
      })
    }
    return r
  })
}
