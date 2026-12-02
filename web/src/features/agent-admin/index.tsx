import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  adminListAffWithdrawals,
  adminListAgentApplications,
  adminReviewAffWithdrawal,
} from '@/features/agent-join/api'
import { resolveAgentProgramSummary } from '@/features/agent-join/lib/schema'
import type { AgentApplication } from '@/features/agent-join/types'
import { useStatus } from '@/hooks/use-status'

import { ApplicationReviewDialog } from './components/application-review-dialog'

export function AgentAdminPage() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const queryClient = useQueryClient()
  const program = resolveAgentProgramSummary(
    status as Record<string, unknown> | undefined
  )
  const [selectedApp, setSelectedApp] = useState<AgentApplication | null>(null)
  const [reviewOpen, setReviewOpen] = useState(false)

  const appsQuery = useQuery({
    queryKey: ['admin-agent-applications'],
    queryFn: () => adminListAgentApplications({ p: 1, page_size: 50 }),
  })

  const withdrawalsQuery = useQuery({
    queryKey: ['admin-aff-withdrawals'],
    queryFn: () => adminListAffWithdrawals({ p: 1, page_size: 50 }),
  })

  const withdrawalMutation = useMutation({
    mutationFn: (params: {
      id: number
      status: 'paid' | 'rejected'
      admin_note?: string
    }) =>
      adminReviewAffWithdrawal(params.id, {
        status: params.status,
        admin_note: params.admin_note,
      }),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('agentAdmin.withdrawalHandled'))
        void queryClient.invalidateQueries({
          queryKey: ['admin-aff-withdrawals'],
        })
        return
      }
      toast.error(res.message || t('agentAdmin.reviewFailed'))
    },
  })

  const apps = appsQuery.data?.data?.items ?? []
  const withdrawals = withdrawalsQuery.data?.data?.items ?? []

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Partner Program')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='mx-auto flex w-full max-w-7xl flex-col gap-4'>
          <p className='text-muted-foreground text-sm'>
            {t('agentAdmin.pageDesc')}
          </p>
          <Tabs defaultValue='applications' className='space-y-4'>
        <TabsList>
          <TabsTrigger value='applications'>
            {t('agentAdmin.tabApplications')} ({apps.length})
          </TabsTrigger>
          <TabsTrigger value='withdrawals'>
            {t('agentAdmin.tabWithdrawals')} ({withdrawals.length})
          </TabsTrigger>
        </TabsList>

        <TabsContent value='applications' className='space-y-3'>
          {apps.length === 0 ? (
            <Card className='rounded-2xl py-0'>
              <CardContent className='text-muted-foreground p-8 text-center text-sm'>
                {t('agentAdmin.emptyApplications')}
              </CardContent>
            </Card>
          ) : (
            apps.map((item) => (
              <Card key={item.id} className='rounded-2xl py-0'>
                <CardContent className='flex flex-wrap items-center justify-between gap-4 p-5'>
                  <div className='space-y-1'>
                    <div className='flex items-center gap-2'>
                      <span className='font-semibold'>
                        #{item.id} · {item.site_name}
                      </span>
                      <code className='bg-muted rounded px-1.5 py-0.5 font-mono text-xs'>
                        {item.subdomain_slug}.{program.subdomain_base}
                      </code>
                      <StatusBadge variant='info'>{item.status}</StatusBadge>
                    </div>
                    <div className='text-muted-foreground text-xs'>
                      {t('User')}: {item.username} (#{item.user_id}) · ¥
                      {item.amount_cny} ({item.wholesale_group}) ·{' '}
                      {t('agentJoin.contact.wechatLabel')}:{' '}
                      {item.contact_wechat || '-'}
                    </div>
                    <div className='text-muted-foreground text-xs'>
                      {item.promotion_channel}
                    </div>
                  </div>
                  <Button
                    size='sm'
                    onClick={() => {
                      setSelectedApp(item)
                      setReviewOpen(true)
                    }}
                  >
                    {t('agentAdmin.handleBtn')}
                  </Button>
                </CardContent>
              </Card>
            ))
          )}
        </TabsContent>

        <TabsContent value='withdrawals' className='space-y-3'>
          {withdrawals.length === 0 ? (
            <Card className='rounded-2xl py-0'>
              <CardContent className='text-muted-foreground p-8 text-center text-sm'>
                {t('agentAdmin.emptyWithdrawals')}
              </CardContent>
            </Card>
          ) : (
            withdrawals.map((w) => {
              let badgeVariant: 'warning' | 'success' | 'danger' = 'warning'
              if (w.status === 'paid') {
                badgeVariant = 'success'
              } else if (w.status === 'rejected') {
                badgeVariant = 'danger'
              }
              return (
                <Card key={w.id} className='rounded-2xl py-0'>
                  <CardContent className='flex flex-wrap items-center justify-between gap-4 p-5'>
                    <div className='space-y-1'>
                      <div className='flex items-center gap-2'>
                        <span className='font-bold tabular-nums'>
                          ¥{w.estimated_cny.toFixed(2)}
                        </span>
                        <span className='text-sm font-medium'>
                          {w.username} (#{w.user_id})
                        </span>
                        <StatusBadge variant={badgeVariant}>
                          {w.status}
                        </StatusBadge>
                      </div>
                      <div className='text-muted-foreground text-xs'>
                        {w.payout_channel.toUpperCase()} · {w.payee_name} ·{' '}
                        {w.payee_account}
                        {w.user_note ? ` · ${w.user_note}` : ''}
                      </div>
                    </div>
                    {w.status === 'pending' ? (
                      <div className='flex items-center gap-2'>
                        <Button
                          size='sm'
                          variant='outline'
                          disabled={withdrawalMutation.isPending}
                          onClick={() =>
                            withdrawalMutation.mutate({
                              id: w.id,
                              status: 'rejected',
                              admin_note: t('agentAdmin.defaultRejectNote'),
                            })
                          }
                        >
                          {t('Reject')}
                        </Button>
                        <Button
                          size='sm'
                          disabled={withdrawalMutation.isPending}
                          onClick={() =>
                            withdrawalMutation.mutate({
                              id: w.id,
                              status: 'paid',
                            })
                          }
                        >
                          {t('agentAdmin.markPaidBtn')}
                        </Button>
                      </div>
                    ) : null}
                  </CardContent>
                </Card>
              )
            })
          )}
        </TabsContent>
      </Tabs>
        </div>

        <ApplicationReviewDialog
          open={reviewOpen}
          onOpenChange={setReviewOpen}
          application={selectedApp}
          subdomainBase={program.subdomain_base}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
