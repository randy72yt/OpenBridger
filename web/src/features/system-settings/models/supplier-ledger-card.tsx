import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { Card, CardHeader, CardTitle, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { api } from '@/lib/api'

import type { PricingApiResponse } from './pricing-control-types'

type Ledger = {
  last_task: {
    status: string
    updated_at: number
    error?: string
    result?: {
      unmatched_invoice_lines?: number
      invoice_review_reasons?: Record<string, number>
      ob_requests_without_invoice?: number
    }
  } | null
  scopes: { channel_id: number; key_ref: string; through: number }[]
  exposures: {
    channel_id: number
    model: string
    held_nano_usd: number
    review_id?: string
    frozen: boolean
  }[]
  pending: {
    ID: string
    ChannelID: number
    ModelName: string
    RequestID: string
    HeldNanoUSD: number
    CreatedAt: number
  }[]
  statements: {
    id: string
    channel_id: number
    key_label: string
    observed_at: number
    row_total: string
    reported_total: string
    row_count: number
    reported_count: number
    status: string
  }[]
}

type InvoiceLine = {
  id: string
  line_id: number
  upstream_request_id: string
  occurred_at: number
  upstream_model: string
  settlement_group: string
  supplier_quota: string
  prompt_tokens?: number
  completion_tokens?: number
}
type Match = {
  line: InvoiceLine
  match: string
  usage_check?: string
  ob_request_id?: string
  ob_quota?: number
  ob_prompt_tokens?: number
  ob_completion_tokens?: number
  response_usage?: {
    usage_present: boolean
    prompt_tokens?: number
    completion_tokens?: number
    prompt_estimated?: boolean
    completion_estimated?: boolean
  }
}
const reviewLabels: Record<string, string> = {
  ambiguous_identity: 'Multiple matching records',
  missing_supplier_request_id: 'Supplier request ID missing',
  missing_ob_request: 'OB request missing',
  missing_ob_key: 'OB log missing supplier key',
  different_ob_key: 'Supplier key differs',
  ob_error_log: 'OB recorded an error',
  usage_mismatch: 'Token counts differ',
}
export function SupplierLedgerCard() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['pricing-control', 'supplier-ledger'],
    queryFn: async () => {
      const { data } = await api.get<PricingApiResponse<Ledger>>(
        '/api/pricing-control/supplier-ledger'
      )
      if (!data.success) throw new Error(data.message)
      return data.data
    },
    refetchInterval: 60000,
  })
  const [scope, setScope] = useState<{
    channel_id: number
    key_ref: string
  } | null>(null)
  const [offset, setOffset] = useState(0)
  const [line, setLine] = useState<number | null>(null)
  const invoices = useQuery({
    queryKey: ['pricing-control', 'invoices', scope, offset],
    enabled: scope !== null,
    queryFn: async () => {
      const { data } = await api.get<PricingApiResponse<InvoiceLine[]>>(
        '/api/pricing-control/supplier-charges',
        { params: { ...scope, limit: 20, offset } }
      )
      if (!data.success) {
        throw new Error(data.message)
      }
      return data.data
    },
  })
  const match = useQuery({
    queryKey: ['pricing-control', 'invoice-match', scope, line],
    enabled: scope !== null && line !== null,
    queryFn: async () => {
      const { data } = await api.get<PricingApiResponse<Match[]>>(
        '/api/pricing-control/supplier-charges',
        { params: { ...scope, line_id: line } }
      )
      if (!data.success) {
        throw new Error(data.message)
      }
      return data.data
    },
  })
  const [confirm, setConfirm] = useState(false)
  const [id, setId] = useState('')
  const [note, setNote] = useState('')
  const [resume, setResume] = useState(false)
  const review = useMutation({
    mutationFn: async () => {
      const { data } = await api.post<PricingApiResponse<boolean>>(
        '/api/pricing-control/supplier-holds/review',
        { id, evidence: note, resume }
      )
      if (!data.success) throw new Error(data.message)
    },
    onSuccess: () => {
      setConfirm(false)
      setId('')
      setNote('')
      setResume(false)
      void query.refetch()
    },
  })
  const ledger = query.data
  const task = ledger?.last_task
  const time = (v: number) => new Date(v * 1000).toLocaleString()
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Supplier billing reconciliation')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-2 text-sm'>
        {query.isError && (
          <p role='alert'>{t('Unable to load billing status')}</p>
        )}
        {!ledger && query.isLoading && <p>{t('Loading...')}</p>}
        {ledger && (
          <p>
            {task
              ? `${time(task.updated_at)} · ${task.status}`
              : t('Awaiting first collection')}
          </p>
        )}
        {task?.error && <p role='alert'>{task.error}</p>}
        {task?.result?.unmatched_invoice_lines != null && (
          <p>
            {t('Unmatched supplier rows')} ·{' '}
            {task.result.unmatched_invoice_lines} ·{' '}
            {t('Requests without invoice')} ·{' '}
            {task.result.ob_requests_without_invoice}
          </p>
        )}
        {Object.entries(task?.result?.invoice_review_reasons ?? {}).map(
          ([reason, count]) => (
            <p key={reason}>
              {t(reviewLabels[reason] ?? reason)} · {count}
            </p>
          )
        )}
        {ledger?.scopes?.map((s) => (
          <p key={s.channel_id + s.key_ref}>
            #{s.channel_id} · {s.key_ref.slice(0, 8)} · {t('Collected through')}{' '}
            {time(s.through)}
            <Button
              variant='link'
              onClick={() => {
                setScope(s)
                setOffset(0)
                setLine(null)
              }}
            >
              {t('View supplier charges')}
            </Button>
          </p>
        ))}
        {scope && (
          <section aria-label={t('View supplier charges')}>
            {(invoices.isLoading || match.isFetching) && (
              <p>{t('Loading...')}</p>
            )}
            {(invoices.error || match.error) && (
              <p role='alert'>{(invoices.error || match.error)?.message}</p>
            )}
            {invoices.data?.length === 0 && <p>{t('No records')}</p>}
            {invoices.data?.map((r) => (
              <div key={r.id}>
                {time(r.occurred_at)} · {r.upstream_model} ·{' '}
                {r.settlement_group} · {t('Supplier quota charged')}{' '}
                {r.supplier_quota}
                <Button variant='link' onClick={() => setLine(r.line_id)}>
                  {r.upstream_request_id || String(r.line_id)}
                </Button>
              </div>
            ))}
            {match.data?.map((r) => (
              <p key={r.line.id}>
                {r.match} · {r.usage_check} · {t('OB request ID')}{' '}
                {r.ob_request_id ?? '—'} · OB quota {r.ob_quota ?? '—'}
                <br />
                {t('Input / output tokens')} · {t('Supplier invoice')}{' '}
                {r.line.prompt_tokens ?? '—'}/{r.line.completion_tokens ?? '—'}
                {' · '}
                {t('Upstream response')}{' '}
                {r.response_usage?.prompt_tokens ?? '—'}/
                {r.response_usage?.completion_tokens ?? '—'}
                {' · '}OB {r.ob_prompt_tokens ?? '—'}/
                {r.ob_completion_tokens ?? '—'}
                {r.response_usage?.prompt_estimated && (
                  <> · {t('Input estimated locally')}</>
                )}
                {r.response_usage?.completion_estimated && (
                  <> · {t('Output estimated locally')}</>
                )}
              </p>
            ))}
            <Button
              variant='outline'
              disabled={offset === 0}
              onClick={() => {
                setLine(null)
                setOffset(offset - 20)
              }}
            >
              {t('Previous')}
            </Button>
            <Button
              variant='outline'
              disabled={invoices.data?.length !== 20}
              onClick={() => {
                setLine(null)
                setOffset(offset + 20)
              }}
            >
              {t('Next')}
            </Button>
          </section>
        )}
        {ledger?.exposures?.map((e) => (
          <p key={`${e.channel_id}/${e.model}`}>
            #{e.channel_id} · {e.model} · {t('Unreconciled reserved cost')} USD{' '}
            {(e.held_nano_usd / 1e9).toFixed(9)}{' '}
            {e.frozen && t('Suspended for billing review')}
            {e.review_id && (
              <Button
                variant='link'
                onClick={() => {
                  setId(e.review_id ?? '')
                  setNote('')
                  setResume(true)
                }}
              >
                {t('Resume after resolving final hold')}
              </Button>
            )}
          </p>
        ))}
        {!!ledger?.pending?.length && (
          <details>
            <summary>{t('Oldest pending reservations')}</summary>
            {ledger.pending.map((r) => (
              <p key={r.ID}>
                #{r.ChannelID} · {r.ModelName} · {time(r.CreatedAt)} ·{' '}
                {t('OB request ID')} {r.RequestID} · USD{' '}
                {(r.HeldNanoUSD / 1e9).toFixed(9)}
                {Date.now() / 1000 - r.CreatedAt >= 7200 && (
                  <Button
                    variant='link'
                    onClick={() => {
                      setId(r.ID)
                      setNote('')
                      setResume(false)
                    }}
                  >
                    {t('Resolve reservation')}
                  </Button>
                )}
              </p>
            ))}
          </details>
        )}
        {id && (
          <div className='space-y-2'>
            <p>{ledger?.pending?.find((r) => r.ID === id)?.RequestID}</p>
            <Input
              aria-label={t('Billing review evidence')}
              placeholder={t('Billing review evidence')}
              value={note}
              onChange={(e) => setNote(e.target.value)}
              maxLength={1024}
            />
            <label>
              <input
                type='checkbox'
                checked={resume}
                onChange={(e) => setResume(e.target.checked)}
              />{' '}
              {t('Resume after resolving final hold')}
            </label>
            <Button
              disabled={!note.trim() || review.isPending}
              onClick={() => setConfirm(true)}
            >
              {t('Resolve reservation')}
            </Button>
            <Button variant='ghost' onClick={() => setId('')}>
              {t('Cancel')}
            </Button>
            {review.error && <p role='alert'>{review.error.message}</p>}
          </div>
        )}
        <ConfirmDialog
          open={confirm}
          onOpenChange={setConfirm}
          title={t('Resolve reservation')}
          desc={t('Review and release this reservation?')}
          isLoading={review.isPending}
          handleConfirm={() => {
            setConfirm(false)
            review.mutate()
          }}
        />
        {ledger?.statements?.map((s) => (
          <p key={s.id}>
            #{s.channel_id} · {s.key_label} · {time(s.observed_at)} ·{' '}
            {s.row_count}/{s.reported_count} · {t('Sum of displayed charges')}{' '}
            {s.row_total} · {t('Provider summary')} {s.reported_total} ·{' '}
            {t(
              (
                {
                  total_mismatch: 'Statement total mismatch',
                  incomplete: 'Incomplete statement',
                } as Record<string, string>
              )[s.status] ?? 'Display evidence only'
            )}
          </p>
        ))}
      </CardContent>
    </Card>
  )
}
