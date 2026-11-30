import { fireEvent, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { expect, it, vi } from 'vitest'

import { SubscriptionPlansCard } from '../subscription-plans-card'

vi.mock('@tanstack/react-router', async (load) => ({
  ...(await load<typeof import('@tanstack/react-router')>()),
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))
vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    currency: { usdExchangeRate: 7, quotaPerUnit: 1000 },
  }),
}))
vi.mock('@/features/subscriptions/api', async (load) => ({
  ...(await load<typeof import('@/features/subscriptions/api')>()),
  getPublicPlans: async () => ({
    success: true,
    data: [
      {
        plan: {
          id: 2,
          title: 'Example',
          currency: 'CNY',
          price_amount: 39,
          total_amount: 4800,
          duration_unit: 'month',
          duration_value: 1,
          quota_reset_period: 'never',
          allow_wallet_overflow: false,
        },
      },
    ],
  }),
  getSelfSubscriptionFull: async () => ({
    success: true,
    data: {
      billing_preference: 'subscription_only',
      subscriptions: [],
      all_subscriptions: [],
    },
  }),
}))

it('shows the same grant and wallet rule on the storefront and at checkout', async () => {
  render(<SubscriptionPlansCard topupInfo={null} />)
  const terms = /4,?800 quota for the full term/
  const fallback = /blocks wallet fallback/
  expect(await screen.findByText(terms)).toBeVisible()
  expect(screen.getByText('¥39.00')).toBeVisible()
  expect(screen.getByText(fallback)).toBeVisible()
  expect(
    screen.getByRole('link', { name: 'View model prices' })
  ).toHaveAttribute('href', '/pricing')
  fireEvent.click(screen.getByRole('button', { name: 'Subscribe Now' }))
  const checkout = within(await screen.findByRole('dialog'))
  expect(
    checkout.getByText(/USD 1 of metered usage consumes 1,?000 quota/)
  ).toBeVisible()
  expect(checkout.getByText('¥39.00')).toBeVisible()
  expect(checkout.getByText(terms)).toBeVisible()
  expect(checkout.getByText(fallback)).toBeVisible()
})
