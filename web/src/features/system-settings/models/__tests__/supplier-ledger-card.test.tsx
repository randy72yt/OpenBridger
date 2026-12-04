import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { CashReconciliationCard } from '../cash-reconciliation-card'
import { SupplierLedgerCard } from '../supplier-ledger-card'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), post: vi.fn() } }))

it('keeps upstream units separate and drills into the selected credential and charge', async () => {
  const ref = 'a'.repeat(64)
  vi.mocked(api.get)
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          last_task: {
            status: 'succeeded',
            updated_at: 100,
            result: { invoice_review_reasons: { usage_mismatch: 1 } },
          },
          scopes: [{ channel_id: 2, key_ref: ref, through: 100 }],
          exposures: [],
          pending: [],
          statements: [
            {
              id: 'obs',
              channel_id: 3,
              key_label: 'web',
              observed_at: 100,
              row_count: 54,
              reported_count: 54,
              row_total: '0.159064',
              reported_total: '12.4791',
              status: 'total_mismatch',
            },
          ],
        },
      },
    })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: [
          {
            id: 'bill',
            line_id: 7,
            upstream_request_id: 'supplier-request',
            occurred_at: 100,
            upstream_model: 'luna',
            settlement_group: 'standard',
            supplier_quota: '12.000004',
          },
        ],
      },
    })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: [
          {
            line: { id: 'bill', prompt_tokens: 14, completion_tokens: 5 },
            match: 'request_id',
            usage_check: 'mismatch',
            response_usage: {
              usage_present: true,
              prompt_tokens: 9,
              completion_tokens: 1,
            },
            ob_prompt_tokens: 9,
            ob_completion_tokens: 1,
            ob_request_id: 'ob-request',
            ob_quota: 3,
          },
        ],
      },
    })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierLedgerCard />
    </QueryClientProvider>
  )
  expect(await screen.findByText(/Statement total mismatch/)).toHaveTextContent(
    '0.159064'
  )
  fireEvent.click(
    await screen.findByRole('button', { name: 'View supplier charges' })
  )
  fireEvent.click(
    await screen.findByRole('button', { name: 'supplier-request' })
  )
  expect(await screen.findByText(/ob-request/)).toHaveTextContent('OB quota 3')
  expect(screen.getByText(/ob-request/)).toHaveTextContent(
    /Supplier invoice 14\/5.*Upstream response 9\/1.*OB 9\/1/
  )
  expect(screen.getByText(/Token counts differ/)).toHaveTextContent('1')
  expect(api.get).toHaveBeenCalledWith(
    '/api/pricing-control/supplier-charges',
    {
      params: expect.objectContaining({
        key_ref: ref,
        channel_id: 2,
        line_id: 7,
      }),
    }
  )
})


it('reconciles a wallet export and shows confirmed income and cost in statement currency', async () => {
  const client = new QueryClient()
  const input = { user_id: 1, statement_ref: 'closed-wallet' }
  vi.mocked(api.post).mockResolvedValueOnce({ data: { success: true, data: {
    statement_ref: 'closed-wallet', currency: 'CNY', requests: [
      { request_id: 'wallet-use', after_fee_amount: '9.2', supplier_cost: '3', contribution: '6.2', sources: [{ source: 'topup:paid', merchant_settled: true }] },
    ] } } })
  const { unmount } = render(<QueryClientProvider client={client}><CashReconciliationCard /></QueryClientProvider>)
  fireEvent.change(screen.getByLabelText('Statement file (JSON)'), {
    target: { files: [{ size: 50, text: async () => JSON.stringify(input) }] },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Reconcile statement' }))
  expect(await screen.findByText('wallet-use')).toBeVisible()
  expect(screen.getByText('6.2')).toBeVisible()
  expect(api.post).toHaveBeenCalledWith('/api/pricing-control/wallet-reconciliation', input)
  unmount()
  client.clear()
})
