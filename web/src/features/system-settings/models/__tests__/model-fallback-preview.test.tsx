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
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ModelFallbackPreviewCard } from '../model-fallback-preview'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn() } }))

describe('model fallback price preview', () => {
  it('loads only on selection and shows costs, missing values, and blockers', async () => {
    vi.mocked(api.get)
      .mockResolvedValueOnce({
        data: { success: true, data: ['luna', 'unplanned'] },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            groups: [{ group: 'campus', multiplier: 0.8, channel_ids: [1] }],
            cost_routes: [
              {
                user_group: 'campus',
                sales_group: 'campus',
                funding: 'wallet',
                min_bytes: 1,
                max_bytes: 1024,
                max_output_tokens: 32,
                stream: false,
                mode: 'shadow',
                version: 'approval-1',
                outcome: 'scenario_eligible',
                selected_channel: 3,
                primary_channel_id: 1,
                candidates: [
                  {
                    channel_id: 3,
                    upstream_model: 'luna',
                    cash_cost_usd: '0.000003',
                    calculated_cost_bound_usd: '0.000006',
                    approved_ceiling_usd: '0.000007',
                    estimated_margin: '0.35',
                    projected_profit_usd: '0.000009',
                    estimated_user_quota: 38,
                    user_quota_delta_from_primary: 2,
                    estimate: { cost_group: 'supplier-a' },
                  },
                  {
                    channel_id: 1,
                    upstream_model: 'luna',
                    estimated_user_quota: 36,
                    user_quota_delta_from_primary: 0,
                    estimate: {},
                  },
                ],
              },
            ],
            pricing: [],
            plans: [
              {
                id: 1,
                title: 'Campus pass',
                price_amount: 9,
                currency: 'CNY',
                access: 'eligible',
                eligible_groups: ['campus'],
                upgrade_group: 'campus',
                total_amount: 5000,
                quota_reset_period: 'weekly',
              },
              {
                id: 2,
                title: 'Faculty pass',
                price_amount: 19,
                currency: 'CNY',
                access: 'unavailable',
                upgrade_group: 'faculty',
                total_amount: 1000,
                quota_reset_period: 'never',
              },
              {
                id: 3,
                title: 'Wallet plan',
                price_amount: 5,
                currency: 'CNY',
                access: 'depends_on_user_group',
                upgrade_group: '',
                total_amount: 200,
                quota_reset_period: 'never',
              },
            ],
          },
        },
      })
      .mockResolvedValue({
        data: {
          success: true,
          data: {
            sell_tier: 'standard',
            minimum_margin_bps: 1000,
            sell: [{ metric: 'input', usd: 2 }],
            primary: {
              channel_id: 1,
              name: 'primary',
              settlement_group: 'standard',
              source: 'calibration',
              costs: [{ metric: 'input', usd: 1, margin_bps: 5000 }],
              blockers: ['routing_unverified'],
            },
            backup: {
              channel_id: 2,
              name: 'backup',
              settlement_group: 'secondary',
              source: 'policy',
              costs: [{ metric: 'input', usd: 3, margin_bps: -5000 }],
              blockers: ['below_margin_floor', 'incomplete_billing_dimensions'],
            },
          },
        },
      })
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <ModelFallbackPreviewCard
          policies={[
            {
              public_model: 'luna',
              service_tier: 'default',
              primary_channel_id: 1,
              backup_channel_id: 2,
              minimum_margin_bps: 1000,
              target_margin_bps: 3000,
              overhead_bps: 0,
              fallback_probability_bps: 0,
              auto_publish_change_bps: 0,
              price_locked: false,
              enabled: true,
            },
          ]}
        />
      </QueryClientProvider>
    )
    expect(
      await screen.findByRole('option', { name: 'unplanned' })
    ).toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalledWith(
      '/api/pricing-control/fallback-preview',
      expect.anything()
    )
    fireEvent.change(screen.getByRole('combobox'), {
      target: { value: 'luna' },
    })
    expect(
      await screen.findByText('Below margin floor in this scenario')
    ).toBeInTheDocument()
    expect(api.get).toHaveBeenCalledWith(
      '/api/pricing-control/fallback-preview',
      { params: { model: 'luna' } }
    )
    expect(
      within(
        screen.getByRole('table', { name: 'Model fallback price preview' })
      ).getByText('(-50%)')
    ).toBeInTheDocument()
    fireEvent.click(screen.getByText('Plan scope and revenue'))
    expect(screen.getByText(/Campus pass/)).toHaveTextContent('Weekly')
    expect(screen.getByText(/Faculty pass/)).toHaveTextContent(
      'No eligible route for this model'
    )
    expect(screen.getByText(/Wallet plan/)).toHaveTextContent(
      'Depends on the buyer’s current group'
    )
    fireEvent.click(screen.getByText(/Verified purchase routes/))
    expect(screen.getByText(/Selected channel #3/)).toBeInTheDocument()
    expect(screen.getByText('0.000003')).toBeInTheDocument()
    expect(screen.getByText('0.000006')).toBeInTheDocument()
    expect(screen.getByText('0.000007')).toBeInTheDocument()
    expect(screen.getByText('35.00%')).toBeInTheDocument()
    const routes = within(
      screen.getByRole('table', { name: 'Verified purchase routes' })
    )
    expect(
      routes.getByRole('columnheader', {
        name: 'Estimated user charge (OB quota)',
      })
    ).toBeInTheDocument()
    expect(
      routes.getByRole('columnheader', {
        name: 'Change vs primary (OB quota) #1',
      })
    ).toBeInTheDocument()
    expect(routes.getByRole('cell', { name: '38' })).toBeInTheDocument()
    expect(routes.getByRole('cell', { name: '+2' })).toBeInTheDocument()
    expect(routes.getByRole('cell', { name: '0' })).toBeInTheDocument()
    expect(
      routes.getAllByRole('cell', { name: 'Pending verification' })
    ).toHaveLength(5)
    expect(routes.getByRole('cell', { name: '0.000009' })).toBeInTheDocument()
    fireEvent.click(screen.getByText(/Verified purchase routes/))
    fireEvent.change(screen.getByLabelText('Sales group'), {
      target: { value: JSON.stringify(['campus']) },
    })
    expect(
      within(
        screen.getByRole('table', { name: 'Model fallback price preview' })
      ).getByText('(37.5%)')
    ).toBeInTheDocument()

    expect(
      within(screen.getByRole('row', { name: /Cache read/ })).getAllByText('—')
    ).toHaveLength(3)
  })
})
