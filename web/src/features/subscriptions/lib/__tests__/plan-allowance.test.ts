import type { TFunction } from 'i18next'
import { describe, expect, it } from 'vitest'

import type { SubscriptionPlan } from '../../types'
import {
  formatDuration,
  formatPlanAllowance,
  formatPlanWalletFallback,
  formatResetPeriod,
} from '../format'
import { PLAN_FORM_DEFAULTS } from '../plan-form'

const t = ((key: string, values?: { amount: string }) =>
  key.replace('{{amount}}', values?.amount ?? '')) as TFunction
const plan = {
  ...PLAN_FORM_DEFAULTS,
  id: 1,
  total_amount: 500,
} as SubscriptionPlan

describe('subscriber-facing allowance terms', () => {
  it('distinguishes a term grant, recurring grants, and uncapped plans', () => {
    expect(
      formatPlanAllowance({ ...plan, quota_reset_period: 'never' }, t)
    ).toBe('500 quota for the full term')
    for (const quota_reset_period of [
      'daily',
      'weekly',
      'monthly',
      'custom',
    ] as const) {
      expect(formatPlanAllowance({ ...plan, quota_reset_period }, t)).toBe(
        '500 quota per reset period'
      )
    }
    expect(formatPlanAllowance({ ...plan, total_amount: 0 }, t)).toBe(
      'No plan quota cap'
    )
  })
  it('keeps nonintegral intervals exact in both the term and reset labels', () => {
    expect(
      formatDuration({ duration_unit: 'custom', custom_seconds: 3700 }, t)
    ).toBe('3700 seconds')
    expect(
      formatResetPeriod(
        { quota_reset_period: 'custom', quota_reset_custom_seconds: 90 },
        t
      )
    ).toBe('90 seconds')
  })
  it('reflects the per-plan wallet rule without promising automatic overflow', () => {
    expect(
      formatPlanWalletFallback({ ...plan, allow_wallet_overflow: false }, t)
    ).toContain('blocks wallet fallback')
    expect(
      formatPlanWalletFallback({ ...plan, allow_wallet_overflow: true }, t)
    ).toContain('all active plans')
  })
})
