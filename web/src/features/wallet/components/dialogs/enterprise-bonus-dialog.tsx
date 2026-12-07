import { Gift, ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import type { SystemStatus } from '@/features/auth/types'
import { resolvePlatformContact } from '@/lib/platform-contact'

export interface EnterpriseBonusDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  status: SystemStatus | null
  username?: string
  amount: number
}

export function EnterpriseBonusDialog(props: EnterpriseBonusDialogProps) {
  const { t } = useTranslation()
  const contact = resolvePlatformContact(props.status)
  const sampleBase = props.amount >= 200 ? props.amount : 500
  const sampleTotal = Math.round(sampleBase * 1.12)
  const noteExample = props.username
    ? `技术服务+${props.username}`
    : '技术服务+用户名'

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Corporate Zero-Fee Channel · +12% Extra Credit')}
      description={t(
        'For top-ups of ¥200 or more, transfer via our corporate Alipay channel with zero gateway fee and receive +12% bonus permanent credit.'
      )}
      contentClassName='sm:max-w-md'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <Button
          variant='outline'
          onClick={() => props.onOpenChange(false)}
          className='w-full sm:w-auto'
        >
          {t('Close')}
        </Button>
      }
    >
      <div className='rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-3.5'>
        <div className='flex items-center gap-2 text-sm font-semibold text-emerald-700 dark:text-emerald-400'>
          <Gift className='h-4 w-4 shrink-0' aria-hidden='true' />
          <span>
            {t('Pay ¥{{pay}} → Receive ¥{{receive}} permanent credit', {
              pay: sampleBase,
              receive: sampleTotal,
            })}
          </span>
        </div>
        <p className='text-muted-foreground mt-1 text-xs'>
          {t(
            'Principal never expires and works across all models and API keys.'
          )}
        </p>
      </div>

      <div className='space-y-3 rounded-xl border p-3.5 text-sm'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span className='text-muted-foreground text-xs'>
            {t('Business WeChat')}
          </span>
          {contact.wechatId ? (
            <div className='flex items-center gap-1.5 font-medium'>
              <span>{contact.wechatId}</span>
              <CopyButton value={contact.wechatId} />
            </div>
          ) : (
            <span className='text-muted-foreground text-xs'>
              {t('To be announced')}
            </span>
          )}
        </div>

        {contact.email && (
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs'>
              {t('Contact email')}
            </span>
            <div className='flex items-center gap-1.5 font-medium'>
              <span>{contact.email}</span>
              <CopyButton value={contact.email} />
            </div>
          </div>
        )}

        <div className='flex flex-wrap items-center justify-between gap-2 border-t pt-2.5'>
          <span className='text-muted-foreground text-xs'>
            {t('Recommended transfer note')}
          </span>
          <div className='flex items-center gap-1.5 font-mono text-xs font-medium'>
            <span>{noteExample}</span>
            <CopyButton value={noteExample} />
          </div>
        </div>
      </div>

      {contact.wechatQrCode && (
        <div className='flex flex-col items-center gap-2 rounded-xl border bg-muted/20 p-4'>
          <img
            src={contact.wechatQrCode}
            alt={t('Business WeChat QR Code')}
            className='h-44 w-44 rounded-lg border bg-white object-contain p-1.5'
          />
          <span className='text-muted-foreground text-xs'>
            {t('Scan with WeChat to get corporate Alipay account & instant credit')}
          </span>
        </div>
      )}

      <div className='text-muted-foreground flex items-start gap-2 text-xs'>
        <ShieldCheck className='mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-600' aria-hidden='true' />
        <span>
          {t(
            'Direct retail accounts enjoy +12% bonus credit on ¥200+ corporate transfers (partner site owners already enjoy wholesale rates and settle 1:1). Invoices are supported.'
          )}
        </span>
      </div>
    </Dialog>
  )
}
