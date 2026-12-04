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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { formatResetPeriod } from '@/features/subscriptions/lib/format'
import type { SubscriptionPlan } from '@/features/subscriptions/types'
import { api } from '@/lib/api'

import { SettingsCard } from '../components/settings-card'
import type {
  ModelPricePolicy,
  PricingApiResponse,
} from './pricing-control-types'
import { formatPricingNumber } from './pricing-format'

type Metric = 'input' | 'output' | 'cache_read'
type Rate = {
  metric: Metric
  usd: number | null
  margin_bps?: number
  suggested_usd?: number
}
type Channel = {
  channel_id: number
  name: string
  settlement_group: string
  source: string
  costs: Rate[] | null
  blockers: string[]
}

type Preview = {
  sell_tier: string
  sell: Rate[] | null
  primary: Channel
  backup: Channel
  minimum_margin_bps: number
}

const metrics = [
  ['input', 'Input'],
  ['output', 'Output'],
  ['cache_read', 'Cache read'],
] as const

const sourceLabels: Record<string, string> = {
  calibration: 'Calibrated estimate',
  adjusted: 'Adjusted estimate',
  verified_groups: 'Verified settlement terms',
}

const reasons: Record<string, string> = {
  outstanding_budget_exhausted: 'Unreconciled purchase limit reached',
  outstanding_terms_unverified: 'Unverified outstanding purchase budget',
  outstanding_budget_unavailable: 'Purchase reservation unavailable',
  statement_only_evidence: 'Display evidence only',
  usage_bound_unverified: 'Supplier usage limit unverified',
  purchase_ceiling_exceeded: 'Purchase cost exceeds approved ceiling',
  outside_group: 'Channel unavailable for this group',
  not_configured: 'No channel configured',
  routing_unverified: 'Routing not verified',
  incomplete_billing_dimensions: 'Full billing rules not verified',
  policy_disabled: 'Pricing policy disabled',
  channel_disabled: 'Channel unavailable',
  observation_only: 'Procurement observation only',
  sell_price_unavailable: 'Comparable selling price unavailable',
  no_current_quote: 'No current offer',
  settlement_cost_unverified: 'Settlement cost not verified',
  below_margin_floor: 'Below margin floor in this scenario',
}

export function ModelFallbackPreviewCard({
  policies,
}: {
  policies: ModelPricePolicy[]
}) {
  const { t } = useTranslation()
  const [model, setModel] = useState('')
  const [scenario, setScenario] = useState('')
  const policyModels = policies
    .filter(
      (p) =>
        p.service_tier === 'default' &&
        p.public_model !== '*' &&
        p.scope !== 'global'
    )
    .map((p) => p.public_model)
  const catalog = useQuery({
    queryKey: ['pricing-control', 'sales-inventory'],
    queryFn: async () => {
      const { data } = await api.get<PricingApiResponse<string[]>>(
        '/api/pricing-control/sales-inventory'
      )
      if (!data.success || !Array.isArray(data.data)) {
        throw new Error('Pricing inventory unavailable')
      }
      return data.data
    },
  })
  const models = [...new Set([...(catalog.data ?? []), ...policyModels])].sort()
  const selected = models.includes(model) ? model : ''
  const inventory = useQuery({
    queryKey: ['pricing-control', 'sales-inventory', selected],
    enabled: Boolean(selected),
    queryFn: async () => {
      const { data } = await api.get<
        PricingApiResponse<{
          groups: {
            group: string
            multiplier: number | null
            channel_ids: number[]
            user_group_overrides?: Record<string, number>
          }[]
          cost_routes?:
            | {
                user_group: string
                sales_group: string
                funding: string
                plan_id?: number
                min_bytes: number
                max_bytes: number
                min_output_tokens?: number
                max_output_tokens: number
                stream: boolean
                mode: string
                version: string
                outcome: string
                primary_channel_id?: number
                selected_channel?: number
                candidates?: {
                  channel_id: number
                  upstream_model: string
                  projected_profit_usd?: string
                  estimated_user_quota?: number
                  user_quota_delta_from_primary?: number
                  calculated_cost_bound_usd?: string
                  approved_ceiling_usd?: string
                  cash_cost_usd?: string
                  estimated_margin?: string
                  estimate: { cost_group?: string }
                  blocker?: string
                }[]
              }[]
            | null
          pricing: { effective: Record<string, unknown>; version: string }[]
          plans: {
            id: number
            title: string
            upgrade_group: string
            currency: string
            price_amount: number
            total_amount: number
            quota_reset_period: SubscriptionPlan['quota_reset_period']
            quota_reset_custom_seconds: number
            access: 'eligible' | 'unavailable' | 'depends_on_user_group'
            eligible_groups?: string[]
          }[]
        }>
      >('/api/pricing-control/sales-inventory', {
        params: { model: selected },
      })
      if (!data.success || !data.data) {
        throw new Error('Pricing inventory unavailable')
      }
      return data.data
    },
  })
  const preview = useQuery({
    queryKey: ['pricing-control', 'fallback-preview', selected],
    enabled: policyModels.includes(selected),
    queryFn: async () => {
      const response = await api.get<PricingApiResponse<Preview>>(
        '/api/pricing-control/fallback-preview',
        {
          params: { model: selected },
        }
      )
      if (!response.data.success || !response.data.data) {
        throw new Error(response.data.message || 'Pricing preview unavailable')
      }
      return response.data.data
    },
  })
  const scenarios = (inventory.data?.groups ?? []).flatMap((g) => [
    {
      id: JSON.stringify([g.group]),
      label: g.group,
      ratio: g.multiplier,
      channels: g.channel_ids,
    },
    ...Object.entries(g.user_group_overrides ?? {}).map(([user, ratio]) => ({
      id: JSON.stringify([g.group, user]),
      label: `${user} → ${g.group}`,
      channels: g.channel_ids,
      ratio,
    })),
  ])
  const active = scenarios.find((entry) => entry.id === scenario)
  const sellFor = (price: number | null | undefined) =>
    price == null || (active && active.ratio == null)
      ? null
      : price * (active?.ratio ?? 1)
  const inGroup = (id: number) => !active || active.channels.includes(id)
  const data = preview.data
  const blockersFor = (channel: Channel) => {
    if (!data || !active) {
      return channel.blockers
    }
    const reasons = channel.blockers.filter(
      (reason) => reason !== 'below_margin_floor'
    )
    if (!inGroup(channel.channel_id)) {
      return [...reasons, 'outside_group']
    }
    const below = channel.costs?.some((rate) => {
      const sell = sellFor(
        data.sell?.find((item) => item.metric === rate.metric)?.usd
      )
      return (
        sell != null &&
        rate.usd != null &&
        (sell === 0
          ? rate.usd > 0
          : (1 - rate.usd / sell) * 10000 < data.minimum_margin_bps)
      )
    })
    return below ? [...reasons, 'below_margin_floor'] : reasons
  }
  const format = (value: number | null | undefined) =>
    formatPricingNumber(value) || '—'
  return (
    <SettingsCard
      title={t('Model fallback price preview')}
      description={t(
        'USD per million tokens for the displayed tier. Group prices use the effective OB multiplier. Plan revenue requires separate allocation.'
      )}
    >
      <label className='flex max-w-sm flex-col gap-2 text-sm'>
        {t('Model')}
        <select
          className='bg-background rounded-md border px-3 py-2'
          value={selected}
          onChange={(event) => {
            setModel(event.target.value)
            setScenario('')
          }}
        >
          <option value=''>{t('Select a model')}</option>
          {models.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </select>
      </label>
      {(catalog.isError || inventory.isError) && (
        <p role='alert'>{t('Pricing inventory unavailable')}</p>
      )}
      {inventory.data && (
        <div className='space-y-2'>
          <h3 className='font-medium'>{t('Effective sales groups')}</h3>
          <ul>
            {inventory.data.groups.map((g) => (
              <li key={g.group}>
                {g.group} · {g.multiplier ?? '—'}× · {t('Channels')}{' '}
                {g.channel_ids.join(', ')}
                {Object.entries(g.user_group_overrides ?? {}).map(
                  ([user, ratio]) => (
                    <span key={user}>
                      {' '}
                      · {user} → {g.group} {ratio}×
                    </span>
                  )
                )}
              </li>
            ))}
          </ul>
          {(inventory.data.cost_routes ?? []).map((route) => (
            <details
              key={JSON.stringify([
                route.sales_group,
                route.user_group,
                route.plan_id,
                route.funding,
                route.min_bytes,
                route.max_bytes,
                route.min_output_tokens,
                route.max_output_tokens,
                route.stream,
              ])}
            >
              <summary>
                {t('Verified purchase routes')} · {route.user_group} →{' '}
                {route.sales_group} ·{' '}
                {t(
                  route.funding === 'subscription' ? 'Subscription' : 'Wallet'
                )}{' '}
                {route.plan_id ? `#${route.plan_id}` : ''}
              </summary>
              <p>
                {t(
                  route.mode === 'shadow' ? 'Shadow routing' : 'Active routing'
                )}{' '}
                · {route.version} · {route.min_bytes}–{route.max_bytes} B ·{' '}
                {t('Max output tokens')} {route.min_output_tokens || 1}–
                {route.max_output_tokens} ·{' '}
                {t(route.stream ? 'Streaming' : 'Non-streaming')}
              </p>
              <p>
                {route.selected_channel
                  ? `${t('Selected channel')} #${route.selected_channel}`
                  : `${t('No eligible purchase route')} · ${route.outcome}`}
              </p>
              {route.candidates?.length ? (
                <StaticDataTable
                  tableProps={{ 'aria-label': t('Verified purchase routes') }}
                  data={route.candidates}
                  getRowKey={(row) => row.channel_id}
                  columns={[
                    {
                      id: 'channel',
                      header: t('Channel'),
                      cell: (row) => `#${row.channel_id} ${row.upstream_model}`,
                    },
                    {
                      id: 'group',
                      header: t('Settlement group'),
                      cell: (row) => row.estimate.cost_group ?? '—',
                    },
                    {
                      id: 'cost',
                      header: t('Estimated request cost (USD)'),
                      cell: (row) =>
                        row.cash_cost_usd ?? t('Pending verification'),
                    },
                    {
                      id: 'bound',
                      header: t('Calculated upper cost (USD)'),
                      cell: (row) =>
                        row.calculated_cost_bound_usd ?? t('Pending verification'),
                    },
                    {
                      id: 'ceiling',
                      header: t('Approved cost ceiling (USD)'),
                      cell: (row) =>
                        row.approved_ceiling_usd ?? t('Pending verification'),
                    },
                    {
                      id: 'userQuota',
                      header: t('Estimated user charge (OB quota)'),
                      cell: (row) =>
                        row.estimated_user_quota ?? t('Pending verification'),
                    },
                    {
                      id: 'quotaDelta',
                      header: route.primary_channel_id
                        ? `${t('Change vs primary (OB quota)')} #${route.primary_channel_id}`
                        : t('Change vs primary (OB quota)'),
                      cell: (row) => {
                        const delta = row.user_quota_delta_from_primary
                        if (delta == null) return t('Pending verification')
                        if (delta > 0) {
                          return <strong>+{delta}</strong>
                        }
                        return delta
                      },
                    },
                    {
                      id: 'projectedProfit',
                      header: t(
                        'Estimated gross profit at revenue floor (USD)'
                      ),
                      cell: (row) =>
                        row.projected_profit_usd ?? t('Pending verification'),
                    },
                    {
                      id: 'margin',
                      header: t('Minimum estimated margin'),
                      cell: (row) =>
                        row.estimated_margin != null
                          ? `${(Number(row.estimated_margin) * 100).toFixed(
                              2
                            )}%`
                          : t('Pending verification'),
                    },
                    {
                      id: 'blocker',
                      header: t('Blockers'),
                      cell: (row) =>
                        row.blocker
                          ? t(reasons[row.blocker] || row.blocker)
                          : '—',
                    },
                  ]}
                />
              ) : null}
            </details>
          ))}
          {inventory.data.pricing.map((p) => (
            <details key={p.version}>
              <summary>{t('Effective billing rule')}</summary>
              <pre className='overflow-x-auto whitespace-pre-wrap'>
                {JSON.stringify(p.effective, null, 2)}
              </pre>
            </details>
          ))}
          <details>
            <summary>{t('Plan scope and revenue')}</summary>
            <ul>
              {inventory.data.plans.map((plan) => {
                let scope = '—'
                if (plan.access === 'depends_on_user_group') {
                  scope = t('Depends on the buyer’s current group')
                } else if (plan.access === 'unavailable') {
                  scope = t('No eligible route for this model')
                } else if (plan.access === 'eligible') {
                  scope = plan.eligible_groups?.join(', ') || '—'
                }
                return (
                  <li key={plan.id}>
                    {plan.title} · {plan.price_amount} {plan.currency} ·{' '}
                    {plan.upgrade_group || t('Existing user group')} · {scope}
                    <div className='text-muted-foreground'>
                      {t('Total Quota')}{' '}
                      {plan.total_amount === 0
                        ? t('Unlimited')
                        : (plan.total_amount?.toLocaleString() ?? '—')}{' '}
                      · {formatResetPeriod(plan, t)}
                    </div>
                  </li>
                )
              })}
            </ul>
            <p>{t('Per-request plan revenue requires an allocation basis.')}</p>
          </details>
        </div>
      )}
      {selected && !policyModels.includes(selected) && (
        <p>{t('No pricing policy configured')}</p>
      )}
      {selected && policyModels.includes(selected) && preview.isPending && (
        <p role='status' className='text-sm'>
          {t('Loading preview…')}
        </p>
      )}
      {preview.isError && (
        <p role='alert' className='text-sm'>
          {t('Pricing preview unavailable')}
        </p>
      )}
      {data && (
        <div className='space-y-3'>
          <p className='text-muted-foreground text-sm'>
            {t('Tier')}: {data.sell_tier || '—'} · {t('Minimum margin')}:{' '}
            {data.minimum_margin_bps / 100}%
          </p>
          {scenarios.length > 0 && (
            <label className='flex max-w-sm flex-col gap-2 text-sm'>
              {t('Sales group')}
              <select
                className='bg-background rounded-md border px-3 py-2'
                value={active?.id ?? ''}
                onChange={(e) => setScenario(e.target.value)}
              >
                <option value=''>{t('Base selling price')}</option>
                {scenarios.map((x) => (
                  <option value={x.id} key={x.id}>
                    {x.label}
                  </option>
                ))}
              </select>
            </label>
          )}
          <div className='overflow-x-auto'>
            <table
              aria-label={t('Model fallback price preview')}
              className='w-full text-left text-sm'
            >
              <thead>
                <tr className='border-b'>
                  <th scope='col' className='p-2'>
                    {t('Billing metric')}
                  </th>
                  <th scope='col' className='p-2'>
                    {t('Current selling price')}
                  </th>
                  <th scope='col' className='p-2'>
                    {t('Primary channel')}
                  </th>
                  <th scope='col' className='p-2'>
                    {t('Backup channel')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {metrics.map(([key, label]) => (
                  <tr key={key} className='border-b'>
                    <th scope='row' className='p-2 font-medium'>
                      {t(label)}
                    </th>
                    <td className='p-2 tabular-nums'>
                      {format(
                        sellFor(
                          data.sell?.find((rate) => rate.metric === key)?.usd
                        )
                      )}
                    </td>
                    {(
                      [
                        ['primary', data.primary],
                        ['backup', data.backup],
                      ] as const
                    ).map(([role, channel]) => {
                      const rate = channel.costs?.find(
                        (value) => value.metric === key
                      )
                      const sell = sellFor(
                        data.sell?.find((r) => r.metric === key)?.usd
                      )
                      const margin =
                        inGroup(channel.channel_id) &&
                        sell != null &&
                        sell > 0 &&
                        rate?.usd != null
                          ? Math.floor((1 - rate.usd / sell) * 10000) / 100
                          : null
                      return (
                        <td key={role} className='p-2 tabular-nums'>
                          {format(rate?.usd)}
                          {rate?.suggested_usd != null && (
                            <small className='ml-2'>
                              {t('Suggested selling price')}{' '}
                              {format(rate.suggested_usd)}
                            </small>
                          )}
                          {margin != null && (
                            <span className='text-muted-foreground ml-2'>
                              ({margin}%)
                            </span>
                          )}
                        </td>
                      )
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className='grid gap-3 sm:grid-cols-2'>
            {(
              [
                ['Primary channel', data.primary],
                ['Backup channel', data.backup],
              ] as const
            ).map(([label, channel]) => (
              <div
                key={label}
                className='space-y-1 rounded-md border p-3 text-sm'
              >
                <p className='font-medium'>
                  {t(label)}:{' '}
                  {channel.name ||
                    (channel.channel_id ? `#${channel.channel_id}` : '—')}
                </p>
                {channel.source && (
                  <p>
                    {t(sourceLabels[channel.source] ?? 'Offer-based estimate')}{' '}
                    · {channel.settlement_group || '—'}
                  </p>
                )}
                <ul className='text-muted-foreground list-inside list-disc'>
                  {blockersFor(channel).map((reason) => (
                    <li key={reason}>
                      {reasons[reason] ? t(reasons[reason]) : reason}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        </div>
      )}
    </SettingsCard>
  )
}
