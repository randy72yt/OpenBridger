import { useMutation } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table'
import { api } from '@/lib/api'

import type { PricingApiResponse } from './pricing-control-types'

type CashReport = {
  currency: string
  statement_ref: string
  unallocated?: string
  requests: {
    request_id: string
    after_fee_amount?: string
    supplier_cost?: string
    contribution?: string
    sources: { source: string; merchant_settled: boolean }[]
  }[]
}

const examples = {
  wallet: {
    user_id: 1, from: 1, until_exclusive: 2, currency: 'CNY', statement_ref: '',
    opening_quota: 0, closing_quota: 108, total_credits: 120, total_debits: 12,
    settlements: { ORDER_ID: { reference: '', currency: 'CNY', gross: '100', fee: '8', refund: '0', fee_returned: '0' } },
    costs: { REQUEST_ID: { reference: '', currency: 'CNY', lines: [
      { channel_id: 1, key_ref: '', line_id: 1, batch: '', batch_cash: '10', batch_supplier_quota: '100' },
    ] } },
  },
  subscription: {
    user_id: 1, trade_no: '', until_exclusive: 2, term_consumed_quota: 10, statement_ref: '',
    settlement: { reference: '', currency: 'CNY', gross: '100', fee: '8', refund: '0', fee_returned: '0' },
  },
}

export function CashReconciliationCard() {
  const { t } = useTranslation()
  const [file, setFile] = useState<File>()
  const [download, setDownload] = useState('')
  const check = useMutation({
    mutationFn: async (statement: File) => {
      if (statement.size > 4 * 1024 * 1024) throw new Error(t('Statement exceeds 4 MB'))
      const input = JSON.parse(await statement.text())
      if (!input || typeof input !== 'object' || Array.isArray(input)) {
        throw new Error(t('Invalid statement'))
      }
      const kind = Object.hasOwn(input, 'trade_no') ? 'subscription' : 'wallet'
      const { data } = await api.post<PricingApiResponse<CashReport>>(
        `/api/pricing-control/${kind}-reconciliation`, input
      )
      if (!data.success) throw new Error(data.message || t('Invalid statement'))
      return data.data
    },
  })
  const report = check.data
  useEffect(() => {
    if (!report) { setDownload(''); return }
    const url = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' }))
    setDownload(url)
    return () => URL.revokeObjectURL(url)
  }, [report])

  return (
    <Card>
      <CardHeader><CardTitle>{t('Cash reconciliation')}</CardTitle></CardHeader>
      <CardContent className='space-y-4'>
        <p className='text-muted-foreground text-sm'>{t('Use a closed wallet or subscription statement. Include merchant settlements and all billed supplier attempts to confirm contribution.')}</p>
        <div className='flex flex-wrap gap-4 text-sm'>
          {(['wallet', 'subscription'] as const).map((kind) => (
            <a key={kind} className='underline' download={`${kind}-statement.json`}
              href={`data:application/json;charset=utf-8,${encodeURIComponent(JSON.stringify(examples[kind], null, 2))}`}>
              {kind === 'wallet' ? t('Wallet statement template') : t('Subscription statement template')}
            </a>
          ))}
        </div>
        <Label htmlFor='cash-statement'>{t('Statement file (JSON)')}</Label>
        <Input id='cash-statement' type='file' accept='.json,application/json' disabled={check.isPending}
          onChange={(event) => { check.reset(); setFile(event.target.files?.[0]) }} />
        <Button disabled={!file || check.isPending} onClick={() => file && check.mutate(file)}>
          {t('Reconcile statement')}
        </Button>
        {check.error && <p role='alert'>{check.error.message}</p>}
        {report && (
          <>
            <p className='text-sm'>{report.statement_ref} · {report.currency}</p>
            {report.unallocated !== undefined && <p>{t('Unallocated term income')} · {report.unallocated} {report.currency}</p>}
            <Table>
              <TableHeader><TableRow>
                {['Request ID', 'Funding source', 'After payment fees', 'Supplier cost', 'Confirmed contribution'].map((key) =>
                  <TableHead key={key}>{t(key)}</TableHead>
                )}
              </TableRow></TableHeader>
              <TableBody>{report.requests.slice(0, 50).map((row) =>
                <TableRow key={row.request_id}>
                  <TableCell>{row.request_id}</TableCell>
                  <TableCell>{row.sources.map((part) => part.source).join(', ')}</TableCell>
                  <TableCell>{row.after_fee_amount ?? '—'}</TableCell>
                  <TableCell>{row.supplier_cost ?? '—'}</TableCell>
                  <TableCell>{row.contribution ?? '—'}</TableCell>
                </TableRow>
              )}</TableBody>
            </Table>
            {download && <a className='text-sm underline' href={download} download='cash-reconciliation.json'>{t('Download full reconciliation')} ({report.requests.length})</a>}
          </>
        )}
      </CardContent>
    </Card>
  )
}
