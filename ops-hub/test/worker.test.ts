import { describe, expect, it, vi } from 'vitest'
import worker from '../src/index'
import { buildDailyBriefingCard, runHealthAndAlertPass } from '../src/monitor'
import { consumePendingP1Notices, runUpstreamNoticePass } from '../src/notices'
import { sendWeComCard } from '../src/wecom'
import type { Env, KVStoreLike } from '../src/types'

function createMemoryKV(): KVStoreLike {
  const map = new Map<string, string>()
  return {
    async get(key: string) {
      return map.get(key) ?? null
    },
    async put(key: string, value: string) {
      map.set(key, value)
    },
    async delete(key: string) {
      map.delete(key)
    },
  }
}

function createTestEnv(): Env {
  return {
    OPS_STATE: createMemoryKV(),
    OB_BASE_URL: 'https://openbridger.example',
    NETGO_OPS_URL: 'https://ops.netgo.example/api/netgo-ops/snapshot',
    DASHBOARD_PASSPHRASE: 'correct-horse-battery-staple-99',
    SESSION_SIGNING_SECRET: '0123456789abcdef0123456789abcdef0123456789abcdef',
    OB_OPS_TOKEN: 'ob-secret-token-0123456789abcdef0123456789',
    NETGO_OPS_TOKEN: 'ng-secret-token-0123456789abcdef0123456789',
    WECOM_WEBHOOK_URL: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-hook',
  }
}

describe('ops-hub authentication, CSRF, lockout, and alert engine', () => {
  it('enforces same-origin CSRF, brute-force lockout, HttpOnly cookie attributes, and server-side logout revocation', async () => {
    const env = createTestEnv()

    // Unauthenticated /api/hub returns 401
    const unauth = await worker.fetch(new Request('https://hub.example/api/hub'), env)
    expect(unauth.status).toBe(401)

    // Cross-origin login attempt is rejected with 403
    const crossOrigin = await worker.fetch(
      new Request('https://hub.example/api/auth/login', {
        method: 'POST',
        headers: { Origin: 'https://evil.example', 'Content-Type': 'application/json' },
        body: JSON.stringify({ passphrase: env.DASHBOARD_PASSPHRASE }),
      }),
      env
    )
    expect(crossOrigin.status).toBe(403)

    // 5 wrong login attempts trigger 429 lockout on the 6th attempt even with valid passphrase
    for (let i = 0; i < 5; i++) {
      const bad = await worker.fetch(
        new Request('https://hub.example/api/auth/login', {
          method: 'POST',
          headers: {
            Origin: 'https://hub.example',
            'CF-Connecting-IP': '203.0.113.9',
            'Content-Type': 'application/json',
          },
          body: JSON.stringify({ passphrase: 'wrong-passphrase-attempt' }),
        }),
        env
      )
      expect(bad.status).toBe(401)
    }

    const lockedOut = await worker.fetch(
      new Request('https://hub.example/api/auth/login', {
        method: 'POST',
        headers: {
          Origin: 'https://hub.example',
          'CF-Connecting-IP': '203.0.113.9',
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ passphrase: env.DASHBOARD_PASSPHRASE }),
      }),
      env
    )
    expect(lockedOut.status).toBe(429)

    // Valid login from clean IP issues __Host-ops_sid with HttpOnly; SameSite=Strict; Secure
    const loginRes = await worker.fetch(
      new Request('https://hub.example/api/auth/login', {
        method: 'POST',
        headers: {
          Origin: 'https://hub.example',
          'CF-Connecting-IP': '203.0.113.10',
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ passphrase: env.DASHBOARD_PASSPHRASE }),
      }),
      env
    )
    expect(loginRes.status).toBe(200)
    const setCookie = loginRes.headers.get('Set-Cookie') || ''
    expect(setCookie).toContain('__Host-ops_sid=')
    expect(setCookie).toContain('HttpOnly')
    expect(setCookie).toContain('SameSite=Strict')
    expect(setCookie).toContain('Secure')

    const cookiePair = setCookie.split(';')[0]

    // Logout immediately revokes server-side KV session so replaying old cookie fails with 401
    const logoutRes = await worker.fetch(
      new Request('https://hub.example/api/auth/logout', {
        method: 'POST',
        headers: { Origin: 'https://hub.example', Cookie: cookiePair },
      }),
      env
    )
    expect(logoutRes.status).toBe(200)

    const replayAfterLogout = await worker.fetch(
      new Request('https://hub.example/api/hub', {
        headers: { Cookie: cookiePair },
      }),
      env
    )
    expect(replayAfterLogout.status).toBe(401)
  })

  it('pushes WeCom alert on node/model degradation, deduplicates during cooldown, and sends recovery card', async () => {
    const env = createTestEnv()
    const pushedCards: string[] = []

    let acceptPush = false
    let nodeOnline = false
    let modelAvail = 60.0

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url.includes('openbridger.example/api/ops/snapshot')) {
        return new Response(
          JSON.stringify({
            success: true,
            data: {
              generated_at: 1700000000,
              version: '0.1.6',
              uptime_seconds: 3600,
              db_healthy: true,
              pricing_control_enabled: true,
              pending_pricing_proposals: 0,
              currency: { display_currency: 'CNY', usd_exchange_rate: 7.2, price_ratio: 7.2 },
              today: { cash_revenue_cny: 88, consumption_cny: 30, estimated_gross_profit_cny: 18, paid_order_count: 3, new_users: 2 },
              last_7d: { cash_revenue_cny: 560, estimated_gross_profit_cny: 120 },
              daily_trend_7d: [],
              channels: { total: 3, enabled: 3, auto_disabled: 0, manually_disabled: 0, low_balance_count: 0, total_balance_usd: 50 },
              models: {
                models: [
                  {
                    model_name: 'gpt-6.2-astra',
                    real: { requests: 10, success: 6, avg_latency_ms: 900, avg_ttft_ms: 300, avg_tps: 40 },
                    probe: { requests: 0, success: 0, avg_latency_ms: 0, avg_ttft_ms: 0 },
                    client_error: { requests: 0 },
                    availability_24h: modelAvail,
                    availability_7d: 99,
                    error_codes: {},
                    last_probe_at: 0,
                    probe_tier: 'cheap',
                  },
                ],
                probe_budget_used_quota: 0,
                probe_budget_quota: 500000,
                generated_at: 1700000000,
              },
            },
          }),
          { status: 200 }
        )
      }
      if (url.includes('ops.netgo.example/api/netgo-ops/snapshot')) {
        return new Response(
          JSON.stringify({
            success: true,
            data: {
              generated_at: 1700000000,
              db_ok: true,
              host: { overall: 'healthy', timestamp_utc: '', disk_percent: 32, memory_available_percent: 55, backup_age_seconds: 900, checks: [], failures: [] },
              today: { cash_revenue_cny: 68, paid_order_count: 2, paying_users: 2, new_users: 5 },
              last_7d: { cash_revenue_cny: 420, paid_order_count: 14 },
              users: { total_users: 200, active_subscribers: 95 },
              tickets: { open_tickets: 0, pending_reply_tickets: 0 },
              nodes_summary: { total: 1, visible: 1, online_visible: nodeOnline ? 1 : 0, offline_visible: nodeOnline ? 0 : 1 },
              nodes: [{ id: 1, name: '🇯🇵 日本 01', type: 'vless', visible: true, rate: '1', online: nodeOnline, last_check_at: 1700000000, heartbeat_age_seconds: 10 }],
            },
          }),
          { status: 200 }
        )
      }
      if (url.includes('qyapi.weixin.qq.com/cgi-bin/webhook/send')) {
        const reqObj = input as Request
        pushedCards.push(url)
        void reqObj
        return new Response(JSON.stringify({ errcode: acceptPush ? 0 : 93000 }), { status: 200 })
      }
      if (url.includes('api.dddai.dev/api/notice') || url.includes('api.dddai.dev/api/status')) {
        return new Response(JSON.stringify({ success: true, data: {} }), { status: 200 })
      }
      throw new Error(`Unexpected fetch: ${url}`)
    })

    try {
      await expect(runHealthAndAlertPass(env)).rejects.toThrow(/errcode=93000/)
      expect(pushedCards).toHaveLength(1)
      pushedCards.length = 0
      acceptPush = true

      // Pass 1: fires 2 alerts (degraded OB model + offline NetGo node)
      await runHealthAndAlertPass(env)
      expect(pushedCards.length).toBe(2)

      // Pass 2 within cooldown: deduplicated (0 new pushes!)
      await runHealthAndAlertPass(env)
      expect(pushedCards.length).toBe(2)

      // Pass 3 after recovery: fires 2 recovery notifications!
      nodeOnline = true
      modelAvail = 99.5
      await runHealthAndAlertPass(env)
      expect(pushedCards.length).toBe(4)
    } finally {
      fetchSpy.mockRestore()
    }
  })
})

describe('WeCom delivery acknowledgments', () => {
  const card = { title: 'Test', description: '<div class="gray">12:00</div><div class="normal">Test alert</div>' }

  it('sends plain-text @all payload on webhook so Personal WeChat plugin renders full content', async () => {
    const sentBodies: Array<Record<string, unknown>> = []
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_url, init) => {
      sentBodies.push(JSON.parse(String(init?.body || '{}')) as Record<string, unknown>)
      return Response.json({ errcode: 0 })
    })
    try {
      await expect(sendWeComCard(createTestEnv(), card)).resolves.toBeUndefined()
      const sentBody = sentBodies[0]
      expect(sentBody?.msgtype).toBe('text')
      const textObj = sentBody?.text as { content?: string; mentioned_list?: string[] } | undefined
      expect(textObj?.mentioned_list).toEqual(['@all'])
      expect(textObj?.content).toContain('Test')
      expect(textObj?.content).toContain('12:00\nTest alert')
      expect(textObj?.content).not.toContain('<div')
    } finally {
      fetchSpy.mockRestore()
    }
  })

  it.each([
    ['nonzero errcode', '{"errcode":93000}', /errcode=93000/],
    ['missing errcode', '{}', /errcode=-1/],
    ['string errcode', '{"errcode":"0"}', /errcode/],
    ['malformed JSON', '<html>', SyntaxError],
    ['JSON null', 'null', /errcode=-1/],
  ] as const)('rejects a webhook with %s despite HTTP 200', async (_label, body, error) => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(body))
    try {
      await expect(sendWeComCard(createTestEnv(), card)).rejects.toThrow(error)
    } finally {
      fetchSpy.mockRestore()
    }
  })

  it.each(['invaliduser', 'invalidparty', 'invalidtag', 'unlicenseduser'] as const)(
    'rejects partial delivery on message/send when %s is populated',
    async (field) => {
      const env = { ...createTestEnv(), WECOM_CORP_ID: 'test-corp', WECOM_CORP_SECRET: 'test-secret', WECOM_AGENT_ID: '1' }
      const fetchSpy = vi.spyOn(globalThis, 'fetch')
        .mockResolvedValueOnce(Response.json({ errcode: 0, access_token: 'test-token' }))
        .mockResolvedValueOnce(Response.json({ errcode: 0, [field]: 'test-recipient' }))
        .mockResolvedValueOnce(Response.json({ errcode: 0, invaliduser: '', invalidparty: '', invalidtag: '', unlicenseduser: '' }))
      try {
        await expect(sendWeComCard(env, card)).rejects.toThrow(new RegExp(field))
        expect(fetchSpy).toHaveBeenCalledTimes(2)
        await expect(sendWeComCard(env, card)).resolves.toBeUndefined()
        expect(fetchSpy).toHaveBeenCalledTimes(3)
      } finally {
        fetchSpy.mockRestore()
      }
    }
  )

  it('preserves a single expired-token refresh for a self-built application', async () => {
    const env = { ...createTestEnv(), WECOM_CORP_ID: 'test-corp', WECOM_CORP_SECRET: 'test-secret', WECOM_AGENT_ID: '1' }
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json({ errcode: 0, access_token: 'old-token' }))
      .mockResolvedValueOnce(Response.json({ errcode: 42001 }))
      .mockResolvedValueOnce(Response.json({ errcode: 0, access_token: 'new-token' }))
      .mockResolvedValueOnce(Response.json({ errcode: 0 }))
    try {
      await expect(sendWeComCard(env, card)).resolves.toBeUndefined()
      expect(fetchSpy).toHaveBeenCalledTimes(4)
      expect(String(fetchSpy.mock.calls[3][0])).toContain('new-token')
    } finally {
      fetchSpy.mockRestore()
    }
  })
})

describe('Upstream notice monitor, AI triage, fail-open fallback, and catalog sync push', () => {
  it('silently initializes baseline, detects exchange-rate & notice changes, never sends API keys, and falls back to P0 when AI fails', async () => {
    const env: Env = {
      ...createTestEnv(),
      UPSTREAM_NOTICE_SOURCES: JSON.stringify([
        { name: 'dddai', base_url: 'https://api.dddai.dev' },
        { name: 'ssrf-blocked', base_url: 'http://127.0.0.1:8080' },
      ]),
      NOTICE_AI_BASE_URL: 'https://ai.example',
      NOTICE_AI_API_KEY: 'sk-ai-analyzer',
      NOTICE_AI_MODEL: 'deepseek-chat',
    }

    let noticeHtml = '<div>2026-12-10 常规服务运行正常</div>'
    let usdRate = 6.8
    let announcements: Array<Record<string, unknown>> = [
      { id: 1, translations: { zhCN: { content: '<p>历史公告：线路升级完毕</p>' } } },
    ]
    let aiMode: 'ok_p1' | 'timeout' = 'ok_p1'
    let aiCallCount = 0

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      const headers = new Headers(init?.headers)
      if (url.startsWith('https://api.dddai.dev/')) {
        // Security invariant: NEVER leak channel or AI Authorization headers to upstream public notice endpoints
        expect(headers.get('Authorization')).toBeNull()
        if (url.endsWith('/api/notice')) {
          return Response.json({
            success: true,
            data: { id: 100, translations: { zhCN: { content: noticeHtml } } },
          })
        }
        if (url.endsWith('/api/status')) {
          return Response.json({
            success: true,
            data: { usd_exchange_rate: usdRate, quota_per_unit: 500000, announcements },
          })
        }
      }
      if (url === 'https://ai.example/v1/chat/completions') {
        aiCallCount++
        if (aiMode === 'timeout') {
          return new Response('gateway timeout', { status: 504 })
        }
        return Response.json({
          choices: [
            {
              message: {
                content: JSON.stringify({
                  event_type: 'model_change',
                  severity: 'P1',
                  affected_models: ['gpt-6.4-preview'],
                  effective_time: null,
                  summary: '新增 gpt-6.4-preview 预览版上线',
                  action_suggestion: '观察 OB 静默同步结果',
                }),
              },
            },
          ],
        })
      }
      throw new Error(`Unexpected URL: ${url}`)
    })

    try {
      // 1. First run: silent baseline initialization -> 0 AI calls, 0 alerts
      const pass1 = await runUpstreamNoticePass(env, 1700000000, true)
      expect(pass1.p0Alerts).toHaveLength(0)
      expect(pass1.p1Queued).toHaveLength(0)
      expect(aiCallCount).toBe(0)

      // 2. Second run with identical content: SHA-256 deduplication -> 0 AI calls, 0 alerts
      const pass2 = await runUpstreamNoticePass(env, 1700003600, true)
      expect(pass2.p0Alerts).toHaveLength(0)
      expect(pass2.p1Queued).toHaveLength(0)
      expect(aiCallCount).toBe(0)

      // 3. New P1 announcement -> parsed by AI and queued for daily briefing
      announcements = [
        ...announcements,
        { id: 2, translations: { zhCN: { content: '<b>新模型 gpt-6.4-preview 已上线</b>' } } },
      ]
      const pass3 = await runUpstreamNoticePass(env, 1700007200, true)
      expect(aiCallCount).toBe(1)
      expect(pass3.p0Alerts).toHaveLength(0)
      expect(pass3.p1Queued).toHaveLength(1)
      expect(pass3.p1Queued[0]?.summary).toContain('gpt-6.4-preview')

      const p1ForBriefing = await consumePendingP1Notices(env)
      expect(p1ForBriefing).toHaveLength(1)

      // 4. Simultaneous usd_exchange_rate hike (6.8 -> 7.2) + pricing notice while AI endpoint fails (504)
      //    -> deterministic rate P0 + fail-open P0 fallback (zero missed alerts!)
      usdRate = 7.2
      aiMode = 'timeout'
      noticeHtml = '<div>紧急通知：glm-5.4 上游结算倍率上调至 0.8x</div>'
      const pass4 = await runUpstreamNoticePass(env, 1700010800, true)
      expect(pass4.p0Alerts).toHaveLength(2)
      expect(pass4.p0Alerts[0]?.summary).toContain('usd_exchange_rate: 6.8 -> 7.2')
      expect(pass4.p0Alerts[1]?.severity).toBe('P0')
      expect(pass4.p0Alerts[1]?.ai_Fallback).toBe(true)
    } finally {
      fetchSpy.mockRestore()
    }
  })

  it('pushes WeChat alert when OpenBridger reports new silent auto-sync / auto-reprice events and renders margin summary in briefing', async () => {
    const env = createTestEnv()
    const wecomMessages: string[] = []
    let catalogEvents = [
      { id: '1-init', ts: 1700000000, channel_id: 1, action: 'auto_added', model_name: 'gpt-6.1-terra', detail: 'baseline' },
    ]

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url.includes('openbridger.example/api/ops/snapshot')) {
        return Response.json({
          success: true,
          data: {
            generated_at: 1700000100,
            version: '0.1.7',
            uptime_seconds: 1000,
            db_healthy: true,
            pricing_control_enabled: true,
            pending_pricing_proposals: 0,
            currency: { display_currency: 'CNY', usd_exchange_rate: 7.2, price_ratio: 7.2 },
            today: { cash_revenue_cny: 128, consumption_cny: 40, estimated_gross_profit_cny: 32, paid_order_count: 4, new_users: 3 },
            last_7d: { cash_revenue_cny: 680, estimated_gross_profit_cny: 510 },
            daily_trend_7d: [],
            channels: { total: 1, enabled: 1, auto_disabled: 0, manually_disabled: 0, low_balance_count: 0, total_balance_usd: 100 },
            models: { models: [], probe_budget_used_quota: 0, probe_budget_quota: 500000, generated_at: 1700000100 },
            cost_margin_sheet: {
              generated_at: 1700000100,
              total_active_models: 62,
              priced_models: 62,
              min_nominal_margin_pct: 75.0,
              min_margin_model: 'glm-5.4',
              avg_nominal_margin_pct: 88.4,
              below_75_count: 0,
              auto_repriced_count: 1,
              lowest_margin_rows: [],
            },
            catalog_sync_events: catalogEvents,
          },
        })
      }
      if (url.includes('ops.netgo.example/api/netgo-ops/snapshot')) {
        return Response.json({
          success: true,
          data: {
            generated_at: 1700000100,
            db_ok: true,
            host: { overall: 'healthy', timestamp_utc: '', disk_percent: 30, memory_available_percent: 60, backup_age_seconds: 600, checks: [], failures: [] },
            today: { cash_revenue_cny: 50, paid_order_count: 1, paying_users: 1, new_users: 1 },
            last_7d: { cash_revenue_cny: 300, paid_order_count: 8 },
            users: { total_users: 100, active_subscribers: 50 },
            tickets: { open_tickets: 0, pending_reply_tickets: 0 },
            nodes_summary: { total: 1, visible: 1, online_visible: 1, offline_visible: 0 },
            nodes: [{ id: 1, name: 'JP 01', type: 'vless', visible: true, rate: '1', online: true, last_check_at: 1700000100, heartbeat_age_seconds: 10 }],
          },
        })
      }
      if (url.includes('api.dddai.dev/')) {
        return Response.json({ success: true, data: {} })
      }
      if (url.includes('qyapi.weixin.qq.com/cgi-bin/webhook/send')) {
        const parsed = JSON.parse(String(init?.body || '{}')) as { text?: { content?: string } }
        wecomMessages.push(parsed.text?.content || '')
        return Response.json({ errcode: 0 })
      }
      throw new Error(`Unexpected URL: ${url}`)
    })

    try {
      // Pass 1 records initial seen catalog event IDs silently
      const firstPayload = await runHealthAndAlertPass(env)
      expect(wecomMessages).toHaveLength(0)

      const briefing = buildDailyBriefingCard(firstPayload, [
        {
          id: 'p1-1',
          ts: 1700000100,
          channel: 'dddai',
          event_type: 'model_change',
          severity: 'P1',
          affected_models: ['gpt-6.4'],
          effective_time: null,
          summary: '新模型预告',
          action_suggestion: '无需操作',
          raw_excerpt: '',
        },
      ])
      expect(briefing.description).toContain('成本核算：在售 62 款｜平均名义毛利 88.4%｜最低 glm-5.4 (75.0%)')
      expect(briefing.description).toContain('上游 P1 动态 (1)：[dddai] 新模型预告')

      // Pass 2 sees new auto_repriced + auto_added events and immediately pushes to WeChat!
      catalogEvents = [
        { id: '2-reprice', ts: 1700000200, channel_id: 1, action: 'auto_repriced', model_name: 'glm-5.4', detail: '已自动上调至 4.0x 成本' },
        { id: '2-add', ts: 1700000200, channel_id: 1, action: 'auto_added', model_name: 'gpt-6.4', detail: '已静默上架' },
        ...catalogEvents,
      ]
      await runHealthAndAlertPass(env)
      expect(wecomMessages).toHaveLength(1)
      expect(wecomMessages[0]).toContain('glm-5.4')
      expect(wecomMessages[0]).toContain('gpt-6.4')

      // When NETGO_OPS_URL is emptied (paused), NetGo is not polled, stale ng_service error state is cleared, and daily briefing omits NetGo warnings
      await env.OPS_STATE.put('alerts:state:ng_service', JSON.stringify({ active: true, last_sent_at: 1700000000 }))
      const pausedEnv: Env = { ...env, NETGO_OPS_URL: '' }
      const pausedPayload = await runHealthAndAlertPass(pausedEnv)
      expect(pausedPayload.netgo.paused).toBe(true)
      expect(await env.OPS_STATE.get('alerts:state:ng_service')).toBeNull()
      const obOnlyBriefing = buildDailyBriefingCard(pausedPayload)
      expect(obOnlyBriefing.title).toBe('📊 OpenBridger 掌上经营与状态简报')
      expect(obOnlyBriefing.description).not.toContain('NetGo')
    } finally {
      fetchSpy.mockRestore()
    }
  })
})
