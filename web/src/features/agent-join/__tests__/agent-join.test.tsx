/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '@/context/theme-provider'
import {
  getAffiliateCode,
  saveAffiliateCode,
} from '@/features/auth/lib/storage'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AgentJoinPage } from '../index'
import { agentApplicationFormSchema, DEFAULT_AGENT_PROGRAM } from '../lib/schema'

vi.mock('@/hooks/use-notifications', () => ({
  useNotifications: () => ({
    popoverOpen: false,
    setPopoverOpen: vi.fn(),
    unreadCount: 0,
    activeTab: 'announcements',
    setActiveTab: vi.fn(),
    notice: '',
    announcements: [],
    loading: false,
  }),
}))

const originalConfig = useSystemConfigStore.getState()

beforeEach(() => {
  localStorage.clear()
  useSystemConfigStore
    .getState()
    .setConfig({ systemName: 'OpenBridger', footerHtml: '' })
})

afterEach(() => {
  useSystemConfigStore.setState(originalConfig)
  localStorage.clear()
  vi.restoreAllMocks()
})

function renderAgentJoinWithStatus(statusPayload: Record<string, unknown>) {
  const root = createRootRoute()
  const agentJoin = createRoute({
    getParentRoute: () => root,
    path: '/agent-join',
    component: AgentJoinPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([agentJoin]),
    history: createMemoryHistory({ initialEntries: ['/agent-join'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    agent_program: { ...DEFAULT_AGENT_PROGRAM, enabled: true },
    ...statusPayload,
  })

  const utils = render(
    <ThemeProvider>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </ThemeProvider>
  )

  return { ...utils, client }
}

describe('AgentJoinPage', { timeout: 15000 }, () => {
  it('hides offers when the program is disabled', async () => {
    const { client } = renderAgentJoinWithStatus({ agent_program: { enabled: false } })
    expect(await screen.findByText('404')).toBeInTheDocument()
    expect(screen.queryByText('agentJoin.calc.title')).not.toBeInTheDocument()
    client.clear()
  })

  it('hides WeChat ID and QR placeholder when WeChat is unconfigured, and hides whole contact section when all contact fields are empty', async () => {
    const { client, unmount } = renderAgentJoinWithStatus({
      docs_link: '/docs',
      server_address: 'https://openbridger.com',
    })

    expect(
      await screen.findByText('agentJoin.hero.badge')
    ).toBeInTheDocument()
    expect(document.querySelector('.ob-landing-theme')).toBeInTheDocument()
    expect(
      screen.getAllByText('support@openbridger.com').length
    ).toBeGreaterThanOrEqual(1)
    expect(
      screen.queryByTestId('partner-wechat-qr-placeholder')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByTestId('partner-wechat-qr')
    ).not.toBeInTheDocument()

    for (const stepNum of ['01', '02', '03', '04']) {
      expect(screen.getByText(stepNum)).toBeInTheDocument()
    }

    expect(
      screen.queryByText(/快跑|Kokolo779|一镜到底/)
    ).not.toBeInTheDocument()

    client.clear()
    unmount()

    const { client: emptyClient } = renderAgentJoinWithStatus({
      docs_link: '/docs',
      server_address: 'https://openbridger.com',
      contact_email: '',
      contact_wechat_id: '',
      contact_wechat_qrcode: '',
    })

    expect(
      await screen.findByText('agentJoin.hero.badge')
    ).toBeInTheDocument()
    expect(document.getElementById('partner-contact')).not.toBeInTheDocument()
    emptyClient.clear()
  })

  it('renders hot-configured WeChat ID and uploaded WeChat QR image from /api/status', async () => {
    const qrDataUrl =
      'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='
    const { client } = renderAgentJoinWithStatus({
      contact_email: 'support@openbridger.com',
      contact_wechat_id: 'OpenBridger_BD',
      contact_wechat_qrcode: qrDataUrl,
    })

    const wechatMatches = await screen.findAllByText('OpenBridger_BD')
    expect(wechatMatches.length).toBeGreaterThanOrEqual(1)
    const qrBox = screen.getByTestId('partner-wechat-qr')
    const qrImg = qrBox.querySelector('img')
    expect(qrImg).toHaveAttribute('src', qrDataUrl)

    client.clear()
  })

  it('renders 4-tier partner matrix (¥0, ¥98, ¥198, ¥980) and interactive profit calculator', async () => {
    const { client } = renderAgentJoinWithStatus({
      agent_program: {
        enabled: true,
        subdomain_base: 'partner.openbridger.com',
        renewal_monthly_cny: 0,
        rebate_ratio: 0.12,
        min_withdrawal_cny: 50,
        silver_tier_threshold_cny: 3000,
        gold_tier_threshold_cny: 15000,
        gold_tier_discount_ratio: 0.75,
        private_flagship_cny: 2980,
        private_maint_yearly_cny: 599,
        plans: [
          {
            code: 'pilot_98',
            price_cny: 98,
            hosted_months: 12,
            discount_ratio: 0.85,
            group_name: 'agent_campus',
            rebate_target_cny: 1000,
          },
          {
            code: 'pro_198',
            price_cny: 198,
            hosted_months: 12,
            discount_ratio: 0.8,
            group_name: 'agent_pro',
            allow_custom_domain: true,
            white_label: true,
            rebate_target_cny: 2000,
          },
          {
            code: 'private_1280',
            price_cny: 980,
            original_price_cny: 1280,
            hosted_months: 0,
            discount_ratio: 0.75,
            group_name: 'agent_vip',
            self_server: true,
          },
        ],
      },
    })

    expect(
      await screen.findByText('agentJoin.tracks.referral.title')
    ).toBeInTheDocument()
    expect(screen.getByText('agentJoin.calc.title')).toBeInTheDocument()
    expect(screen.getByText('¥0')).toBeInTheDocument()
    expect(screen.getByText('¥98')).toBeInTheDocument()
    expect(screen.getByText('¥198')).toBeInTheDocument()
    expect(screen.getByText('¥980')).toBeInTheDocument()
    expect(screen.getByText('¥1280')).toBeInTheDocument()

    client.clear()
  })

  it('rejects SVG logo URLs and invalid subdomains in client schema while accepting all 3 paid plans', () => {
    const baseValid = {
      plan_code: 'pilot_98' as const,
      site_name: '星火科研 AI',
      subdomain_slug: 'sparklab',
      logo_url: 'https://cdn.openbridger.com/logo.png',
      contact_wechat: 'spark_wx',
      contact_email: '',
      promotion_channel: '课题组与校园群发卡推广',
      agreed_terms: true,
    }
    expect(agentApplicationFormSchema.safeParse(baseValid).success).toBe(true)
    expect(
      agentApplicationFormSchema.safeParse({
        ...baseValid,
        plan_code: 'private_1280',
      }).success
    ).toBe(true)
    expect(
      agentApplicationFormSchema.safeParse({
        ...baseValid,
        logo_url: 'https://evil.example.com/payload.svg',
      }).success
    ).toBe(false)
    expect(
      agentApplicationFormSchema.safeParse({
        ...baseValid,
        subdomain_slug: '-bad--slug-',
      }).success
    ).toBe(false)
    expect(
      agentApplicationFormSchema.safeParse({
        ...baseValid,
        agreed_terms: false,
      }).success
    ).toBe(false)
  })

  it('persists affiliate code with 30-day TTL and drops expired attribution', () => {
    saveAffiliateCode('campus88')
    expect(getAffiliateCode()).toBe('campus88')

    localStorage.setItem(
      'aff',
      JSON.stringify({ code: 'expired01', expiresAt: Date.now() - 1000 })
    )
    expect(getAffiliateCode()).toBe('')
  })
})
