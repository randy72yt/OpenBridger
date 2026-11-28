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

import { api } from '@/lib/api'

import { SettingsCard } from '../components/settings-card'
import type {
  ModelPricePolicy,
  PricingApiResponse,
} from './pricing-control-types'
import { formatPricingNumber } from './pricing-format'

type Metric = 'input' | 'output' | 'cache_read'
type Rate = { metric: Metric; usd: number | null; margin_bps?: number }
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

const reasons: Record<string, string> = {
  not_configured: 'No channel configured',
  routing_unverified: 'Routing not verified',
  incomplete_billing_dimensions: 'Full billing rules not verified',
  policy_disabled: 'Pricing policy disabled',
  channel_disabled: 'Channel unavailable',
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
  const models = policies.filter(
    (p) =>
      p.service_tier === 'default' &&
      p.public_model !== '*' &&
      p.scope !== 'global'
  )
  const selected = models.some((p) => p.public_model === model) ? model : ''
  const preview = useQuery({
    queryKey: ['pricing-control', 'fallback-preview', selected],
    enabled: selected !== '',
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
  const data = preview.data
  const format = (value: number | null | undefined) =>
    formatPricingNumber(value) || '—'
  return (
    <SettingsCard
      title={t('Model fallback price preview')}
      description={t(
        'Base scenario in USD per million tokens, before sales group or plan discounts. Estimates do not authorize fallback.'
      )}
    >
      <label className='flex max-w-sm flex-col gap-2 text-sm'>
        {t('Model')}
        <select
          className='bg-background rounded-md border px-3 py-2'
          value={selected}
          onChange={(event) => setModel(event.target.value)}
        >
          <option value=''>{t('Select a model')}</option>
          {models.map((p) => (
            <option key={p.public_model} value={p.public_model}>
              {p.public_model}
            </option>
          ))}
        </select>
      </label>
      {selected && preview.isPending && (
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
          <div className='overflow-x-auto'>
            <table className='w-full text-left text-sm'>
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
                        data.sell?.find((rate) => rate.metric === key)?.usd
                      )}
                    </td>
                    {[data.primary, data.backup].map((channel, index) => {
                      const rate = channel.costs?.find(
                        (value) => value.metric === key
                      )
                      return (
                        <td key={index} className='p-2 tabular-nums'>
                          {format(rate?.usd)}
                          {rate?.margin_bps != null && (
                            <span className='text-muted-foreground ml-2'>
                              ({rate.margin_bps / 100}%)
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
                    (channel.channel_id ? '#' + channel.channel_id : '—')}
                </p>
                {channel.source && (
                  <p>
                    {t(
                      channel.source === 'calibration'
                        ? 'Calibrated estimate'
                        : channel.source === 'adjusted'
                          ? 'Adjusted estimate'
                          : 'Offer-based estimate'
                    )}{' '}
                    · {channel.settlement_group || '—'}
                  </p>
                )}
                <ul className='text-muted-foreground list-inside list-disc'>
                  {channel.blockers.map((reason) => (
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
