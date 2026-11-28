import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  createSelfAffWithdrawal,
  getSelfAffOverview,
} from '@/features/agent-join/api'
import {
  affWithdrawalFormSchema,
  type AffWithdrawalFormValues,
} from '@/features/agent-join/lib/schema'
import { formatQuota } from '@/lib/format'

export interface AffWithdrawalDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSuccessRefresh: () => void
}

export function AffWithdrawalDialog(props: AffWithdrawalDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const overviewQuery = useQuery({
    queryKey: ['self-aff-overview'],
    queryFn: getSelfAffOverview,
    enabled: props.open,
  })

  const overview = overviewQuery.data?.data
  const availableQuota = overview?.aff_quota ?? 0
  const minQuota = overview?.min_withdrawal_quota ?? 0
  const minCNY = overview?.min_withdrawal_cny ?? 50
  const estCNY = overview?.estimated_cny_available ?? 0
  const canSubmit = availableQuota > 0 && availableQuota >= minQuota

  const form = useForm<AffWithdrawalFormValues>({
    resolver: zodResolver(affWithdrawalFormSchema),
    defaultValues: {
      payout_channel: 'alipay',
      payee_name: '',
      payee_account: '',
      user_note: '',
    },
  })

  const mutation = useMutation({
    mutationFn: (values: AffWithdrawalFormValues) =>
      createSelfAffWithdrawal({
        quota_amount: availableQuota,
        payout_channel: values.payout_channel,
        payee_name: values.payee_name,
        payee_account: values.payee_account,
        user_note: values.user_note,
      }),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('wallet.affWithdraw.submitSuccess'))
        void queryClient.invalidateQueries({ queryKey: ['self-aff-overview'] })
        props.onSuccessRefresh()
        form.reset()
        return
      }
      toast.error(res.message || t('wallet.affWithdraw.submitFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('wallet.affWithdraw.submitFailed')
      toast.error(msg)
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('wallet.affWithdraw.dialogTitle')}
      description={t('wallet.affWithdraw.dialogDesc', { minCny: minCNY })}
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Close')}
          </Button>
          <Button
            type='submit'
            form='aff-withdrawal-form'
            disabled={!canSubmit || mutation.isPending}
          >
            {mutation.isPending ? (
              <Loader2 className='mr-2 size-4 animate-spin' />
            ) : null}
            {t('wallet.affWithdraw.submitBtn', {
              cny: estCNY.toFixed(2),
            })}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <div className='bg-muted/40 grid grid-cols-2 gap-3 rounded-xl p-3.5 text-sm'>
          <div>
            <span className='text-muted-foreground text-xs'>
              {t('wallet.affWithdraw.withdrawableBalance')}
            </span>
            <div className='text-foreground mt-0.5 text-base font-bold tabular-nums'>
              ¥{estCNY.toFixed(2)}{' '}
              <span className='text-muted-foreground text-xs font-normal'>
                ({formatQuota(availableQuota)})
              </span>
            </div>
          </div>
          <div>
            <span className='text-muted-foreground text-xs'>
              {t('wallet.affWithdraw.rebateRule')}
            </span>
            <div className='text-foreground mt-0.5 text-base font-semibold'>
              {Math.round((overview?.rebate_ratio ?? 0.12) * 100)}%
            </div>
          </div>
        </div>

        <Form {...form}>
          <form
            id='aff-withdrawal-form'
            onSubmit={form.handleSubmit((v) => mutation.mutate(v))}
            className='space-y-3.5'
          >
            <FormField
              control={form.control}
              name='payout_channel'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('wallet.affWithdraw.channelLabel')}</FormLabel>
                  <div className='grid grid-cols-2 gap-2'>
                    {(['alipay', 'wechat'] as const).map((ch) => (
                      <button
                        key={ch}
                        type='button'
                        aria-pressed={field.value === ch}
                        onClick={() => field.onChange(ch)}
                        className={`rounded-lg border px-3 py-2 text-sm font-medium ${
                          field.value === ch
                            ? 'border-primary bg-primary/10 text-primary'
                            : 'border-border'
                        }`}
                      >
                        {ch === 'alipay'
                          ? t('wallet.affWithdraw.alipay')
                          : t('wallet.affWithdraw.wechat')}
                      </button>
                    ))}
                  </div>
                  <FormMessage />
                </FormItem>
              )}
            />

            <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
              <FormField
                control={form.control}
                name='payee_name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {t('wallet.affWithdraw.payeeNameLabel')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        placeholder={t(
                          'wallet.affWithdraw.payeeNamePlaceholder'
                        )}
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='payee_account'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {t('wallet.affWithdraw.payeeAccountLabel')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        placeholder={t(
                          'wallet.affWithdraw.payeeAccountPlaceholder'
                        )}
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>

            <FormField
              control={form.control}
              name='user_note'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('wallet.affWithdraw.noteLabel')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('wallet.affWithdraw.notePlaceholder')}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </form>
        </Form>

        {overview?.withdrawals && overview.withdrawals.length > 0 ? (
          <div className='space-y-2 border-t pt-3'>
            <div className='text-xs font-semibold'>
              {t('wallet.affWithdraw.recentRecords')}
            </div>
            {overview.withdrawals.slice(0, 5).map((item) => {
              let variant: 'warning' | 'success' | 'danger' = 'warning'
              let statusKey = 'wallet.affWithdraw.statusPending'
              if (item.status === 'paid') {
                variant = 'success'
                statusKey = 'wallet.affWithdraw.statusPaid'
              } else if (item.status === 'rejected') {
                variant = 'danger'
                statusKey = 'wallet.affWithdraw.statusRejected'
              }
              return (
                <div
                  key={item.id}
                  className='bg-muted/30 flex items-center justify-between rounded-lg px-3 py-2 text-xs'
                >
                  <div>
                    <span className='font-semibold tabular-nums'>
                      ¥{item.estimated_cny.toFixed(2)}
                    </span>{' '}
                    <span className='text-muted-foreground'>
                      · {item.payout_channel} ({item.payee_account})
                    </span>
                    {item.admin_note ? (
                      <div className='text-muted-foreground mt-0.5'>
                        {item.admin_note}
                      </div>
                    ) : null}
                  </div>
                  <StatusBadge variant={variant}>{t(statusKey)}</StatusBadge>
                </div>
              )
            })}
          </div>
        ) : null}
      </div>
    </Dialog>
  )
}
