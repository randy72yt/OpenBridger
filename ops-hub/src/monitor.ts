import type {
  AlertEventRecord,
  CombinedHubPayload,
  Env,
  NetGoSnapshot,
  ObCatalogSyncEvent,
  ObSnapshot,
  UpstreamNoticeRecord,
} from './types'
import {
  consumePendingP1Notices,
  getRecentNotices,
  runUpstreamNoticePass,
} from './notices'
import { isWeComConfigured, sendWeComCard } from './wecom'

const RECENT_EVENTS_KEY = 'alerts:recent_events'
const SEEN_CATALOG_EVENTS_KEY = 'alerts:seen_catalog_event_ids'
const STATE_PREFIX = 'alerts:state:'
const MAX_RECENT_EVENTS = 30

interface StoredAlertState {
  active: boolean
  lastSentAt: number
  detail: string
}

function formatBeijingTime(epochSec: number): string {
  const d = new Date((epochSec + 8 * 3600) * 1000)
  const mm = String(d.getUTCMonth() + 1).padStart(2, '0')
  const dd = String(d.getUTCDate()).padStart(2, '0')
  const hh = String(d.getUTCHours()).padStart(2, '0')
  const mi = String(d.getUTCMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}`
}

function fmtMoney(val: number | undefined | null): string {
  if (typeof val !== 'number' || !Number.isFinite(val)) return '0.00'
  return val.toFixed(2)
}

async function fetchOpenBridger(env: Env): Promise<{ reachable: boolean; error?: string; data: ObSnapshot | null }> {
  const baseUrl = (env.OB_BASE_URL || 'https://openbridger.com').replace(/\/+$/, '')
  const token = (env.OB_OPS_TOKEN || '').trim()
  if (!token) {
    return { reachable: false, error: '未配置 OB_OPS_TOKEN', data: null }
  }

  try {
    const resp = await fetch(`${baseUrl}/api/ops/snapshot`, {
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: 'application/json',
      },
      signal: AbortSignal.timeout(8500),
    })
    if (!resp.ok) {
      return { reachable: false, error: `HTTP ${resp.status}`, data: null }
    }
    const body = (await resp.json()) as { success?: boolean; data?: ObSnapshot }
    if (!body.success || !body.data) {
      return { reachable: false, error: '响应格式异常', data: null }
    }
    return { reachable: true, data: body.data }
  } catch (err) {
    return {
      reachable: false,
      error: err instanceof Error ? err.message : '连接超时或失败',
      data: null,
    }
  }
}

async function fetchNetGo(env: Env): Promise<{ reachable: boolean; paused?: boolean; error?: string; data: NetGoSnapshot | null }> {
  const url = (env.NETGO_OPS_URL || '').trim()
  if (!url) {
    return { reachable: false, paused: true, error: '已暂停巡检', data: null }
  }
  const token = (env.NETGO_OPS_TOKEN || '').trim()
  if (!token) {
    return { reachable: false, error: '未配置 NETGO_OPS_TOKEN', data: null }
  }

  try {
    const resp = await fetch(url, {
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: 'application/json',
      },
      signal: AbortSignal.timeout(8500),
    })
    if (!resp.ok) {
      return { reachable: false, error: `HTTP ${resp.status}`, data: null }
    }
    const body = (await resp.json()) as { success?: boolean; data?: NetGoSnapshot }
    if (!body.success || !body.data) {
      return { reachable: false, error: '响应格式异常', data: null }
    }
    return { reachable: true, data: body.data }
  } catch (err) {
    return {
      reachable: false,
      error: err instanceof Error ? err.message : '连接超时或失败',
      data: null,
    }
  }
}

export async function getRecentEvents(env: Env): Promise<AlertEventRecord[]> {
  const raw = await env.OPS_STATE.get(RECENT_EVENTS_KEY)
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

async function appendRecentEvent(env: Env, ev: AlertEventRecord): Promise<void> {
  const list = await getRecentEvents(env)
  list.unshift(ev)
  if (list.length > MAX_RECENT_EVENTS) {
    list.length = MAX_RECENT_EVENTS
  }
  await env.OPS_STATE.put(RECENT_EVENTS_KEY, JSON.stringify(list))
}

export async function collectCombinedHubPayload(env: Env): Promise<CombinedHubPayload> {
  const [openbridger, netgo, recent_events, recent_notices] = await Promise.all([
    fetchOpenBridger(env),
    fetchNetGo(env),
    getRecentEvents(env),
    getRecentNotices(env),
  ])
  return {
    fetched_at: Math.floor(Date.now() / 1000),
    wecom_configured: isWeComConfigured(env),
    openbridger,
    netgo,
    recent_events,
    recent_notices,
  }
}

async function evaluateStatefulCheck(
  env: Env,
  checkId: string,
  isBad: boolean,
  alertTitle: string,
  alertDetail: string,
  recoveryTitle: string,
  nowSec: number,
  cooldownSec: number
): Promise<void> {
  const stateKey = `${STATE_PREFIX}${checkId}`
  const prevRaw = await env.OPS_STATE.get(stateKey)
  let prev: StoredAlertState = { active: false, lastSentAt: 0, detail: '' }
  if (prevRaw) {
    try {
      prev = JSON.parse(prevRaw) as StoredAlertState
    } catch {
      // ignore corrupted state
    }
  }

  if (isBad) {
    const shouldNotify = !prev.active || nowSec - prev.lastSentAt >= cooldownSec
    if (shouldNotify) {
      await appendRecentEvent(env, {
        ts: nowSec,
        level: 'critical',
        title: alertTitle,
        summary: alertDetail,
      })
      if (isWeComConfigured(env)) {
        await sendWeComCard(env, {
          title: alertTitle,
          description: `<div class="gray">${formatBeijingTime(nowSec)} 北京时间</div><div class="highlight">${alertDetail}</div>`,
        })
      }
      await env.OPS_STATE.put(
        stateKey,
        JSON.stringify({ active: true, lastSentAt: nowSec, detail: alertDetail })
      )
    }
    return
  }

  if (prev.active) {
    const summary = `故障已解除（原告警：${prev.detail}）`
    await appendRecentEvent(env, {
      ts: nowSec,
      level: 'recovery',
      title: recoveryTitle,
      summary,
    })
    if (isWeComConfigured(env)) {
      await sendWeComCard(env, {
        title: recoveryTitle,
        description: `<div class="gray">${formatBeijingTime(nowSec)} 北京时间</div><div class="normal">${summary}</div>`,
      })
    }
    await env.OPS_STATE.put(
      stateKey,
      JSON.stringify({ active: false, lastSentAt: nowSec, detail: '' })
    )
  }
}

export async function runHealthAndAlertPass(env: Env): Promise<CombinedHubPayload> {
  const payload = await collectCombinedHubPayload(env)
  const nowSec = payload.fetched_at
  const cooldownSec = Math.max(300, Number.parseInt(env.ALERT_COOLDOWN_SECONDS || '3600', 10) || 3600)
  const modelThreshold = Number.parseFloat(env.MODEL_ALERT_THRESHOLD || '85') || 85
  const minSamples = Number.parseInt(env.MIN_MODEL_SAMPLES || '5', 10) || 5

  // 1. OpenBridger service availability (only evaluate if OB_OPS_TOKEN is set)
  if ((env.OB_OPS_TOKEN || '').trim()) {
    const obBad = !payload.openbridger.reachable || payload.openbridger.data?.db_healthy === false
    const obReason = !payload.openbridger.reachable
      ? `OpenBridger 接口不可达 (${payload.openbridger.error || 'unknown'})`
      : 'OpenBridger 数据库健康检查失败'
    await evaluateStatefulCheck(
      env,
      'ob_service',
      obBad,
      '🚨 OpenBridger 服务异常',
      obReason,
      '✅ OpenBridger 服务已恢复',
      nowSec,
      cooldownSec
    )

    if (payload.openbridger.data) {
      const ob = payload.openbridger.data
      const degradedModels = (ob.models?.models || []).filter((m) => {
        const samples = (m.real?.requests || 0) + (m.probe?.requests || 0)
        return samples >= minSamples && m.availability_24h < modelThreshold
      })
      const modelAlertDetail = degradedModels
        .slice(0, 4)
        .map((m) => `${m.model_name} (${m.availability_24h.toFixed(1)}%)`)
        .join('、')
      await evaluateStatefulCheck(
        env,
        'ob_models',
        degradedModels.length > 0,
        `⚠️ OB 上游模型可用率告警 (${degradedModels.length} 个)`,
        `低于 ${modelThreshold}%：${modelAlertDetail}`,
        '✅ OB 上游模型可用率已全部恢复',
        nowSec,
        cooldownSec
      )

      const chBad = ob.channels.auto_disabled > 0 || ob.channels.low_balance_count > 0
      await evaluateStatefulCheck(
        env,
        'ob_channels',
        chBad,
        '⚠️ OB 上游渠道告警',
        `自动禁用渠道: ${ob.channels.auto_disabled} 个 ｜ 余额<$5渠道: ${ob.channels.low_balance_count} 个`,
        '✅ OB 上游渠道状态已恢复正常',
        nowSec,
        cooldownSec
      )

      await notifyNewCatalogSyncEvents(env, ob.catalog_sync_events || [], nowSec)
    }
  }

  // 2. NetGo host, nodes & tickets (paused cleanly when NETGO_OPS_URL is empty)
  if (!(env.NETGO_OPS_URL || '').trim()) {
    await Promise.all([
      env.OPS_STATE.delete('alerts:state:ng_service'),
      env.OPS_STATE.delete('alerts:state:ng_host'),
      env.OPS_STATE.delete('alerts:state:ng_nodes'),
    ])
  } else if ((env.NETGO_OPS_TOKEN || '').trim()) {
    const ngReachBad = !payload.netgo.reachable || payload.netgo.data?.db_ok === false
    await evaluateStatefulCheck(
      env,
      'ng_service',
      ngReachBad,
      '🚨 NetGo 面板连接异常',
      !payload.netgo.reachable
        ? `NetGo 状态接口不可达 (${payload.netgo.error || 'unknown'})`
        : 'NetGo XBoard 数据库查询异常',
      '✅ NetGo 面板连接已恢复',
      nowSec,
      cooldownSec
    )

    if (payload.netgo.data) {
      const ng = payload.netgo.data
      const hostBad = ng.host.overall === 'unhealthy'
      await evaluateStatefulCheck(
        env,
        'ng_host',
        hostBad,
        '🚨 NetGo 面板主机体检告警',
        `异常项：${(ng.host.failures || []).join(', ') || 'healthcheck unhealthy'}`,
        '✅ NetGo 面板主机体检已恢复',
        nowSec,
        cooldownSec
      )

      const offlineNodes = (ng.nodes || []).filter((n) => n.visible && !n.online)
      await evaluateStatefulCheck(
        env,
        'ng_nodes',
        offlineNodes.length > 0,
        `🚨 NetGo 节点离线 (${offlineNodes.length}/${ng.nodes_summary.visible})`,
        `离线节点：${offlineNodes.map((n) => n.name).join('、')}`,
        '✅ NetGo 全部可见节点已恢复在线',
        nowSec,
        cooldownSec
      )

      // Notify when pending tickets count increases
      const prevTicketsRaw = await env.OPS_STATE.get('alerts:last_pending_tickets')
      const prevTickets = prevTicketsRaw ? Number.parseInt(prevTicketsRaw, 10) || 0 : 0
      const currTickets = ng.tickets?.pending_reply_tickets || 0
      if (currTickets > prevTickets && isWeComConfigured(env)) {
        await sendWeComCard(env, {
          title: `💬 NetGo 有待回复用户工单 (${currTickets})`,
          description: `<div class="gray">${formatBeijingTime(nowSec)} 北京时间</div><div class="normal">当前共有 ${currTickets} 张工单等待管理员回复</div>`,
        })
        await appendRecentEvent(env, {
          ts: nowSec,
          level: 'info',
          title: `💬 NetGo 新待回工单 (${currTickets})`,
          summary: `待回复工单由 ${prevTickets} 增加至 ${currTickets}`,
        })
      }
      await env.OPS_STATE.put('alerts:last_pending_tickets', String(currTickets))
    }
  }

  // 3. Upstream channel announcements & exchange-rate monitoring (hourly throttled via KV)
  const noticeRes = await runUpstreamNoticePass(env, nowSec, false)
  for (const p0 of noticeRes.p0Alerts) {
    const title = `🚨 [OB P0 上游动态] ${p0.channel} - ${p0.summary}`
    const modelsLine =
      p0.affected_models.length > 0 ? `<div class="normal">涉及模型：${p0.affected_models.join(', ')}</div>` : ''
    const timeLine = p0.effective_time ? `<div class="normal">生效时间：${p0.effective_time}</div>` : ''
    await appendRecentEvent(env, {
      ts: nowSec,
      level: 'critical',
      title,
      summary: `${p0.event_type} ｜ ${p0.action_suggestion}`,
    })
    if (isWeComConfigured(env)) {
      await sendWeComCard(env, {
        title,
        description: [
          `<div class="gray">${formatBeijingTime(nowSec)} 北京时间 · 类型 ${p0.event_type}</div>`,
          `<div class="highlight">${p0.summary}</div>`,
          modelsLine,
          timeLine,
          `<div class="normal">建议：${p0.action_suggestion}</div>`,
        ]
          .filter(Boolean)
          .join('\n'),
      })
    }
  }

  return payload
}

async function notifyNewCatalogSyncEvents(
  env: Env,
  events: ObCatalogSyncEvent[],
  nowSec: number
): Promise<void> {
  if (!events || events.length === 0) return
  const seenRaw = await env.OPS_STATE.get(SEEN_CATALOG_EVENTS_KEY)
  if (!seenRaw) {
    // First-run baseline so historical events do not flood WeChat
    await env.OPS_STATE.put(SEEN_CATALOG_EVENTS_KEY, JSON.stringify(events.map((e) => e.id).slice(0, 60)))
    return
  }
  let seenList: string[] = []
  try {
    const parsed = JSON.parse(seenRaw)
    if (Array.isArray(parsed)) seenList = parsed
  } catch {
    // ignore
  }
  const seenSet = new Set(seenList)
  const fresh = events.filter((e) => e.id && !seenSet.has(e.id))
  if (fresh.length === 0) return

  for (const e of fresh) {
    seenSet.add(e.id)
  }
  await env.OPS_STATE.put(SEEN_CATALOG_EVENTS_KEY, JSON.stringify(Array.from(seenSet).slice(-80)))

  const added = fresh.filter((e) => e.action === 'auto_added')
  const removed = fresh.filter((e) => e.action === 'auto_removed')
  const repriced = fresh.filter((e) => e.action === 'auto_repriced')
  const skipped = fresh.filter((e) => e.action === 'compile_skipped')

  const lines: string[] = [`<div class="gray">${formatBeijingTime(nowSec)} 北京时间 · 后台静默同步完成</div>`]
  if (repriced.length > 0) {
    lines.push(
      `<div class="highlight">🛡️ 毛利红线自动调价 (${repriced.length})：${repriced
        .slice(0, 4)
        .map((e) => `${e.model_name} (${e.detail})`)
        .join('；')}</div>`
    )
  }
  if (added.length > 0) {
    lines.push(
      `<div class="normal">✨ 静默上架至 Pro/Turbo (${added.length})：${added
        .slice(0, 8)
        .map((e) => e.model_name)
        .join(', ')}</div>`
    )
  }
  if (removed.length > 0) {
    lines.push(
      `<div class="normal">🧹 下线退役模型 (${removed.length})：${removed
        .slice(0, 8)
        .map((e) => e.model_name)
        .join(', ')}</div>`
    )
  }
  if (skipped.length > 0) {
    lines.push(
      `<div class="highlight">⚠️ 表达式不兼容已跳过 (${skipped.length})：${skipped
        .slice(0, 4)
        .map((e) => e.model_name)
        .join(', ')}</div>`
    )
  }

  const title =
    repriced.length > 0
      ? `🛡️ OB 自动调价兜底与目录同步 (${fresh.length} 项)`
      : `🔄 OB 静默同步上游模型 (+${added.length} / -${removed.length})`

  await appendRecentEvent(env, {
    ts: nowSec,
    level: repriced.length > 0 || skipped.length > 0 ? 'warning' : 'info',
    title,
    summary: `上架 ${added.length} · 下架 ${removed.length} · 自动调价 ${repriced.length} · 跳过 ${skipped.length}`,
  })
  if (isWeComConfigured(env)) {
    await sendWeComCard(env, { title, description: lines.join('\n') })
  }
}

export function buildDailyBriefingCard(
  payload: CombinedHubPayload,
  p1Notices: UpstreamNoticeRecord[] = []
): { title: string; description: string } {
  const lines: string[] = [`<div class="gray">${formatBeijingTime(payload.fetched_at)} 实时汇总</div>`]

  const ob = payload.openbridger.data
  if (ob) {
    const models = ob.models?.models || []
    const healthyModels = models.filter((m) => m.availability_24h >= 95 || (m.real.requests + m.probe.requests) === 0).length
    lines.push(
      `<div class="normal">🟠 OpenBridger：今日营收 ¥${fmtMoney(ob.today.cash_revenue_cny)}（${ob.today.paid_order_count}单）｜消耗 ¥${fmtMoney(ob.today.consumption_cny)}｜毛利 ¥${fmtMoney(ob.today.estimated_gross_profit_cny)}</div>`,
      `<div class="normal">   7日营收 ¥${fmtMoney(ob.last_7d.cash_revenue_cny)}｜模型健康 ${healthyModels}/${models.length}｜渠道余额 $${fmtMoney(ob.channels.total_balance_usd)}</div>`
    )
    if (ob.cost_margin_sheet && ob.cost_margin_sheet.priced_models > 0) {
      const sheet = ob.cost_margin_sheet
      lines.push(
        `<div class="normal">   成本核算：在售 ${sheet.priced_models} 款｜平均名义毛利 ${sheet.avg_nominal_margin_pct.toFixed(1)}%｜最低 ${sheet.min_margin_model} (${sheet.min_nominal_margin_pct.toFixed(1)}%)</div>`
      )
    }
    if (p1Notices.length > 0) {
      const p1Txt = p1Notices
        .slice(0, 3)
        .map((n) => `[${n.channel}] ${n.summary}`)
        .join('；')
      lines.push(`<div class="normal">📢 上游 P1 动态 (${p1Notices.length})：${p1Txt}</div>`)
    }
  } else {
    lines.push(`<div class="highlight">🟠 OpenBridger：暂未连接 (${payload.openbridger.error || '未配置'})</div>`)
  }

  const ng = payload.netgo.data
  if (ng) {
    lines.push(
      `<div class="normal">🔵 NetGo：今日营收 ¥${fmtMoney(ng.today.cash_revenue_cny)}（${ng.today.paid_order_count}单）｜7日 ¥${fmtMoney(ng.last_7d.cash_revenue_cny)}</div>`,
      `<div class="normal">   有效订阅 ${ng.users.active_subscribers}人｜节点在线 ${ng.nodes_summary.online_visible}/${ng.nodes_summary.visible}｜待回工单 ${ng.tickets.pending_reply_tickets}</div>`
    )
  } else if (!payload.netgo.paused) {
    lines.push(`<div class="highlight">🔵 NetGo：暂未连接 (${payload.netgo.error || '未配置'})</div>`)
  }

  return {
    title: payload.netgo.paused ? '📊 OpenBridger 掌上经营与状态简报' : '📊 OB + NetGo 掌上经营与状态简报',
    description: lines.join('\n'),
  }
}

export async function sendDailyBriefing(env: Env): Promise<void> {
  const payload = await collectCombinedHubPayload(env)
  if (!isWeComConfigured(env)) {
    throw new Error('企业微信尚未配置密钥')
  }
  const p1Notices = await consumePendingP1Notices(env)
  const card = buildDailyBriefingCard(payload, p1Notices)
  await sendWeComCard(env, card)
  await appendRecentEvent(env, {
    ts: payload.fetched_at,
    level: 'info',
    title: '📊 已推送双平台经营简报',
    summary: '已向企业微信发送实时汇总卡片',
  })
}
