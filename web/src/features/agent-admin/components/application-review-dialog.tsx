import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { adminUpdateAgentApplication } from '@/features/agent-join/api'
import type {
  AgentApplication,
  AgentApplicationStatus,
} from '@/features/agent-join/types'

export interface ApplicationReviewDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  application: AgentApplication | null
  subdomainBase: string
}

export function ApplicationReviewDialog(props: ApplicationReviewDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const app = props.application

  const [status, setStatus] = useState<AgentApplicationStatus>('pending_review')
  const [siteUrl, setSiteUrl] = useState('')
  const [adminUser, setAdminUser] = useState('admin')
  const [paymentRef, setPaymentRef] = useState('')
  const [wholesaleGroup, setWholesaleGroup] = useState('')
  const [assignGroup, setAssignGroup] = useState(true)
  const [reviewNote, setReviewNote] = useState('')

  useEffect(() => {
    if (app && props.open) {
      setStatus(app.status)
      setSiteUrl(
        app.site_url || `https://${app.subdomain_slug}.${props.subdomainBase}`
      )
      setAdminUser(app.admin_username || 'admin')
      setPaymentRef(app.payment_ref || '')
      setWholesaleGroup(app.wholesale_group || 'agent_pilot')
      setReviewNote(app.review_note || '')
      setAssignGroup(true)
    }
  }, [app, props.open, props.subdomainBase])

  const mutation = useMutation({
    mutationFn: () => {
      if (!app) throw new Error('no application')
      return adminUpdateAgentApplication(app.id, {
        status,
        site_url: status === 'active' ? siteUrl.trim() : app.site_url,
        admin_username: adminUser.trim(),
        payment_ref: paymentRef.trim(),
        wholesale_group: wholesaleGroup.trim(),
        assign_user_group: assignGroup,
        review_note: reviewNote.trim(),
      })
    },
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('agentAdmin.reviewSaved'))
        void queryClient.invalidateQueries({
          queryKey: ['admin-agent-applications'],
        })
        props.onOpenChange(false)
        return
      }
      toast.error(res.message || t('agentAdmin.reviewFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('agentAdmin.reviewFailed')
      toast.error(msg)
    },
  })

  if (!app) return null

  const isPrivateServer = app.plan_code === 'private_1280'
  const cliParts = [
    `./deploy/agent-host/ob-agentctl.sh create ${app.subdomain_slug}`,
    `--site-name "${app.site_name.replaceAll('"', '')}"`,
    `--wholesale-key "<PASTE_AGENT_MAIN_SK_KEY>"`,
    `--admin-user "${adminUser || 'admin'}"`,
    `--domain-base "${props.subdomainBase}"`,
  ]
  if (app.logo_url) cliParts.push(`--logo-url "${app.logo_url}"`)
  if (app.contact_wechat) cliParts.push(`--wechat "${app.contact_wechat}"`)
  if (app.contact_email) cliParts.push(`--email "${app.contact_email}"`)
  const provisionCommand = cliParts.join(' \\\n  ')

  const statusChoices: Array<{ value: AgentApplicationStatus; label: string }> =
    [
      { value: 'pending_review', label: t('agentJoin.status.pendingReview') },
      { value: 'approved_unpaid', label: t('agentJoin.status.approvedUnpaid') },
      {
        value: 'paid_provisioning',
        label: t('agentJoin.status.paidProvisioning'),
      },
      { value: 'active', label: t('agentJoin.status.active') },
      { value: 'rejected', label: t('agentJoin.status.rejected') },
      { value: 'suspended', label: t('agentJoin.status.suspended') },
    ]

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={`${t('agentAdmin.reviewDialogTitle')} #${app.id} (${app.site_name})`}
      description={`${app.username} · ¥${app.amount_cny} · ${app.subdomain_slug}.${props.subdomainBase}`}
      footer={
        <>
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button
            onClick={() => mutation.mutate()}
            disabled={mutation.isPending}
          >
            {mutation.isPending ? (
              <Loader2 className='mr-2 size-4 animate-spin' />
            ) : null}
            {t('Save')}
          </Button>
        </>
      }
    >
      <div className='space-y-4 text-sm'>
        <div className='bg-muted/35 space-y-1.5 rounded-xl p-3 text-xs'>
          <div>
            <strong>{t('agentJoin.form.channelLabel')}:</strong>{' '}
            {app.promotion_channel}
          </div>
          <div>
            <strong>{t('agentJoin.contact.wechatLabel')}:</strong>{' '}
            {app.contact_wechat || '-'} · <strong>Email:</strong>{' '}
            {app.contact_email || '-'}
          </div>
        </div>

        <div className='space-y-1.5'>
          <Label>{t('Status')}</Label>
          <div className='flex flex-wrap gap-2'>
            {statusChoices.map((item) => (
              <button
                key={item.value}
                type='button'
                aria-pressed={status === item.value}
                onClick={() => setStatus(item.value)}
                className={`rounded-full border px-3 py-1 text-xs font-medium ${
                  status === item.value
                    ? 'border-primary bg-primary/10 text-primary'
                    : 'border-border'
                }`}
              >
                {item.label}
              </button>
            ))}
          </div>
        </div>

        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label>{t('agentAdmin.siteUrlLabel')}</Label>
            <Input
              value={siteUrl}
              onChange={(e) => setSiteUrl(e.target.value)}
              placeholder='https://spark.partner.openbridger.com'
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('agentAdmin.wholesaleGroupLabel')}</Label>
            <Input
              value={wholesaleGroup}
              onChange={(e) => setWholesaleGroup(e.target.value)}
            />
          </div>
        </div>

        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label>{t('agentAdmin.paymentRefLabel')}</Label>
            <Input
              value={paymentRef}
              onChange={(e) => setPaymentRef(e.target.value)}
              placeholder='WX/Alipay ref'
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('agentAdmin.subsiteAdminLabel')}</Label>
            <Input
              value={adminUser}
              onChange={(e) => setAdminUser(e.target.value)}
            />
          </div>
        </div>

        <div className='flex items-center gap-2'>
          <Checkbox
            id='assign-wholesale-group'
            checked={assignGroup}
            onCheckedChange={(v) => setAssignGroup(Boolean(v))}
          />
          <Label htmlFor='assign-wholesale-group' className='text-xs'>
            {t('agentAdmin.syncUserGroupCheckbox')}
          </Label>
        </div>

        {isPrivateServer ? (
          <div className='space-y-1.5'>
            <div className='flex items-center justify-between'>
              <Label>{t('agentAdmin.provisionCommandLabel')}</Label>
              <CopyButton value={provisionCommand} />
            </div>
            <pre className='bg-muted overflow-x-auto rounded-xl p-3 font-mono text-xs'>
              {provisionCommand}
            </pre>
          </div>
        ) : (
          <div className='rounded-xl border border-emerald-500/30 bg-emerald-500/8 p-3 text-xs leading-relaxed text-emerald-800 dark:text-emerald-300'>
            {t('agentAdmin.instantCloudActivateHint', {
              domain: `${app.subdomain_slug}.${props.subdomainBase}`,
            })}
          </div>
        )}

        <div className='space-y-1.5'>
          <Label>{t('agentJoin.status.reviewNote')}</Label>
          <Textarea
            rows={2}
            value={reviewNote}
            onChange={(e) => setReviewNote(e.target.value)}
            placeholder={t('agentAdmin.reviewNotePlaceholder')}
          />
        </div>
      </div>
    </Dialog>
  )
}
