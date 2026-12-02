import { ExternalLink, RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

import type {
  AgentApplication,
  AgentApplicationStatus,
  AgentProgramSummary,
} from '../types'

export interface ApplicationStatusCardProps {
  application: AgentApplication
  program: AgentProgramSummary
  contactWeChatId: string
  hasActiveSite: boolean
  onOpenWorkspace: () => void
  onEditResubmit: () => void
  onRefresh: () => void
}

function getStatusMeta(status: AgentApplicationStatus): {
  variant: StatusVariant
  labelKey: string
} {
  switch (status) {
    case 'approved_unpaid':
      return {
        variant: 'warning',
        labelKey: 'agentJoin.status.approvedUnpaid',
      }
    case 'paid_provisioning':
      return {
        variant: 'info',
        labelKey: 'agentJoin.status.paidProvisioning',
      }
    case 'active':
      return { variant: 'success', labelKey: 'agentJoin.status.active' }
    case 'rejected':
      return { variant: 'danger', labelKey: 'agentJoin.status.rejected' }
    case 'suspended':
      return { variant: 'neutral', labelKey: 'agentJoin.status.suspended' }
    default:
      return { variant: 'amber', labelKey: 'agentJoin.status.pendingReview' }
  }
}

export function ApplicationStatusCard(props: ApplicationStatusCardProps) {
  const { t } = useTranslation()
  const app = props.application
  const meta = getStatusMeta(app.status)
  const expectedDomain = `${app.subdomain_slug}.${props.program.subdomain_base}`
  const canEdit =
    app.status === 'pending_review' || app.status === 'rejected'

  return (
    <section
      id='my-agent-application'
      className='relative mx-auto max-w-5xl scroll-mt-24 px-4 py-6 sm:px-6 lg:px-8'
    >
      <Card className='ob-card border-primary/30 rounded-3xl py-0 shadow-none'>
        <CardContent className='space-y-5 p-6 sm:p-8'>
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <div>
              <div className='text-muted-foreground text-xs font-semibold uppercase'>
                {t('agentJoin.status.cardTitle')} #{app.id}
              </div>
              <h3 className='text-foreground mt-1 text-xl font-bold'>
                {app.site_name}{' '}
                <span className='text-muted-foreground font-mono text-sm font-normal'>
                  ({expectedDomain})
                </span>
              </h3>
            </div>
            <div className='flex items-center gap-2'>
              <StatusBadge variant={meta.variant}>
                {t(meta.labelKey)}
              </StatusBadge>
              <Button
                variant='outline'
                size='sm'
                className='h-8 rounded-full px-3'
                onClick={props.onRefresh}
              >
                <RefreshCw className='mr-1.5 size-3.5' aria-hidden='true' />
                {t('Refresh')}
              </Button>
            </div>
          </div>

          <div className='bg-muted/35 grid grid-cols-1 gap-3 rounded-2xl p-4 text-sm sm:grid-cols-3'>
            <div>
              <span className='text-muted-foreground text-xs'>
                {t('agentJoin.status.selectedPlan')}
              </span>
              <div className='text-foreground mt-0.5 font-semibold'>
                ¥{app.amount_cny} ({app.wholesale_group})
              </div>
            </div>
            <div>
              <span className='text-muted-foreground text-xs'>
                {t('agentJoin.status.subdomain')}
              </span>
              <div className='text-foreground mt-0.5 font-mono text-xs font-medium'>
                {app.site_url || `https://${expectedDomain}`}
              </div>
            </div>
            <div>
              <span className='text-muted-foreground text-xs'>
                {t('agentJoin.status.expireAt')}
              </span>
              <div className='text-foreground mt-0.5 font-medium'>
                {app.hosted_expire_at > 0
                  ? new Date(app.hosted_expire_at * 1000).toLocaleDateString()
                  : t('agentJoin.status.afterActivation')}
              </div>
            </div>
          </div>

          {app.review_note ? (
            <div className='border-border bg-background/70 rounded-xl border p-3.5 text-sm'>
              <span className='font-semibold'>
                {t('agentJoin.status.reviewNote')}:{' '}
              </span>
              <span className='text-muted-foreground'>{app.review_note}</span>
            </div>
          ) : null}

          {app.status === 'approved_unpaid' ? (
            <div className='border-primary/30 bg-primary/5 space-y-2 rounded-2xl border p-4 text-sm'>
              <div className='text-foreground font-semibold'>
                {t('agentJoin.status.payNextTitle', { amount: app.amount_cny })}
              </div>
              <p className='text-muted-foreground leading-relaxed'>
                {props.program.payment_instruction ||
                  t('agentJoin.status.payNextDesc', {
                    slug: app.subdomain_slug,
                    id: app.id,
                  })}
              </p>
              {props.contactWeChatId ? (
                <div className='flex items-center gap-2 pt-1'>
                  <span className='text-muted-foreground'>
                    {t('agentJoin.contact.wechatLabel')}:
                  </span>
                  <code className='font-mono font-semibold'>
                    {props.contactWeChatId}
                  </code>
                  <CopyButton value={props.contactWeChatId} />
                </div>
              ) : null}
            </div>
          ) : null}

          {app.status === 'active' && app.site_url ? (
            <div className='space-y-3 rounded-2xl border border-emerald-500/30 bg-emerald-500/5 p-4 text-sm'>
              <div className='flex flex-wrap items-center justify-between gap-3'>
                <div>
                  <div className='font-semibold text-emerald-700 dark:text-emerald-300'>
                    {t('agentJoin.status.activeReadyTitle')}
                  </div>
                  <div className='text-muted-foreground mt-0.5 text-xs'>
                    {t('agentJoin.status.activeReadyHint')}
                  </div>
                </div>
                <div className='flex flex-wrap items-center gap-2'>
                  {props.hasActiveSite ? (
                    <Button
                      size='sm'
                      className='ob-btn-primary h-9 rounded-full px-4 text-xs font-semibold'
                      onClick={props.onOpenWorkspace}
                    >
                      {t('agentJoin.tracks.site.ctaOpenWorkspace')}
                    </Button>
                  ) : null}
                  <a
                    href={app.site_url}
                    target='_blank'
                    rel='noopener noreferrer'
                    className='border-border bg-background inline-flex h-9 items-center gap-1.5 rounded-full border px-4 text-xs font-semibold'
                  >
                    {t('agentJoin.status.openMySite')}
                    <ExternalLink className='size-3.5' aria-hidden='true' />
                  </a>
                </div>
              </div>
            </div>
          ) : null}

          {canEdit ? (
            <div className='flex justify-end'>
              <Button
                variant='outline'
                size='sm'
                className='rounded-full'
                onClick={props.onEditResubmit}
              >
                {t('agentJoin.status.modifyApplication')}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </section>
  )
}
