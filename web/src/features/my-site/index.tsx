import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ExternalLink, Loader2, Trophy } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Progress } from '@/components/ui/progress'
import { Slider } from '@/components/ui/slider'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import {
  getSelfAgentSiteWorkspace,
  settleSelfAgentSiteProfit,
  updateSelfAgentSiteWorkspace,
} from '@/features/agent-join/api'

import { useStatus } from '@/hooks/use-status'
import { NotFoundError } from '@/features/errors/not-found-error'

import { CardsPlaybookTab } from './components/cards-playbook-tab'

export function MySiteWorkspacePage() {
  const { t } = useTranslation()
  const { status, loading } = useStatus()
  const queryClient = useQueryClient()

  const workspaceQuery = useQuery({
    queryKey: ['my-agent-site'],
    queryFn: getSelfAgentSiteWorkspace,
  })

  const data = workspaceQuery.data?.data
  const site = data?.site

  const [siteName, setSiteName] = useState('')
  const [logoUrl, setLogoUrl] = useState('')
  const [notice, setNotice] = useState('')
  const [wechat, setWechat] = useState('')
  const [email, setEmail] = useState('')
  const [customDomain, setCustomDomain] = useState('')
  const [markupRatio, setMarkupRatio] = useState(1.15)
  const [onlineTopup, setOnlineTopup] = useState(true)

  useEffect(() => {
    if (!site) return
    setSiteName(site.site_name)
    setLogoUrl(site.logo_url || '')
    setNotice(site.notice || '')
    setWechat(site.contact_wechat || '')
    setEmail(site.contact_email || '')
    setCustomDomain(site.custom_domain || '')
    setMarkupRatio(site.retail_markup_ratio || 1.15)
    setOnlineTopup(site.support_online_topup)
  }, [site])

  const saveMutation = useMutation({
    mutationFn: () =>
      updateSelfAgentSiteWorkspace({
        site_name: siteName,
        logo_url: logoUrl,
        notice,
        contact_wechat: wechat,
        contact_email: email,
        custom_domain: customDomain,
        retail_markup_ratio: markupRatio,
        support_online_topup: onlineTopup,
      }),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('mySite.settings.saved'))
        void queryClient.invalidateQueries({ queryKey: ['my-agent-site'] })
        return
      }
      toast.error(res.message || t('mySite.settings.saveFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('mySite.settings.saveFailed')
      toast.error(msg)
    },
  })

  const settleMutation = useMutation({
    mutationFn: (target: 'wallet' | 'withdraw') =>
      settleSelfAgentSiteProfit(target),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('mySite.profit.settledSuccess'))
        void queryClient.invalidateQueries({ queryKey: ['my-agent-site'] })
        return
      }
      toast.error(res.message || t('mySite.settings.saveFailed'))
    },
  })

  if (workspaceQuery.isLoading || loading) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('My Partner Site')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='text-muted-foreground p-8 text-sm'>
            {t('Loading...')}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  if (!data?.has_site || !site) {
    if (status?.agent_program?.enabled !== true) return <NotFoundError />
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('My Partner Site')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <Card className='mx-auto max-w-2xl rounded-3xl py-0'>
            <CardContent className='space-y-4 p-8 text-center'>
              <h3 className='text-lg font-bold'>{t('mySite.emptyTitle')}</h3>
              <p className='text-muted-foreground text-sm'>
                {t('mySite.emptyDesc')}
              </p>
              <Link
                to='/agent-join'
                className='ob-btn-primary inline-flex h-10 items-center rounded-full px-6 text-sm font-semibold'
              >
                {t('mySite.goToApplyBtn')}
              </Link>
            </CardContent>
          </Card>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const fullDomain = data.full_subdomain || `${site.subdomain_slug}.partner.openbridger.com`
  const liveUrl = site.custom_domain
    ? `https://${site.custom_domain}`
    : `https://${fullDomain}`
  const rebatePct =
    site.rebate_target_cny > 0
      ? Math.min(
          100,
          Math.round((site.total_gross_turnover_cny / site.rebate_target_cny) * 100)
        )
      : 100
  const feeRatio = data.program?.gateway_fee_ratio ?? 0.08
  const estMarginPct = Math.max(
    0,
    Math.round(
      ((markupRatio * (1 - feeRatio) - site.wholesale_ratio) / markupRatio) *
        100
    )
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('My Partner Site')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='mx-auto flex w-full max-w-7xl flex-col gap-4'>
          {/* Top KPI + Rebate Milestone Banner */}
          <Card className='rounded-2xl py-0'>
            <CardContent className='space-y-4 p-5 sm:p-6'>
              <div className='flex flex-wrap items-center justify-between gap-3'>
                <div>
                  <div className='flex items-center gap-2'>
                    <h2 className='text-lg font-bold'>{site.site_name}</h2>
                    <StatusBadge variant='success'>
                      {(site.wholesale_ratio * 10).toFixed(1)}{' '}
                      {t('agentJoin.plans.discountUnit')}
                    </StatusBadge>
                  </div>
                  <a
                    href={liveUrl}
                    target='_blank'
                    rel='noopener noreferrer'
                    className='text-primary mt-0.5 inline-flex items-center gap-1 font-mono text-xs hover:underline'
                  >
                    {liveUrl}
                    <ExternalLink className='size-3' aria-hidden='true' />
                  </a>
                </div>
                <div className='flex flex-wrap gap-2'>
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={
                      site.profit_quota_balance <= 0 || settleMutation.isPending
                    }
                    onClick={() => settleMutation.mutate('wallet')}
                  >
                    {t('mySite.profit.toWalletBtn')}
                  </Button>
                  <Button
                    size='sm'
                    disabled={
                      site.profit_quota_balance <= 0 || settleMutation.isPending
                    }
                    onClick={() => settleMutation.mutate('withdraw')}
                  >
                    {t('mySite.profit.toWithdrawBtn')}
                  </Button>
                </div>
              </div>

              <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
                <div className='bg-muted/40 rounded-xl p-3'>
                  <span className='text-muted-foreground text-xs'>
                    {t('mySite.kpi.profitBalance')}
                  </span>
                  <div className='mt-1 text-lg font-bold tabular-nums'>
                    ¥{(data.profit_balance_cny ?? 0).toFixed(2)}
                  </div>
                </div>
                <div className='bg-muted/40 rounded-xl p-3'>
                  <span className='text-muted-foreground text-xs'>
                    {t('mySite.kpi.totalProfit')}
                  </span>
                  <div className='mt-1 text-lg font-bold tabular-nums'>
                    ¥{(data.total_profit_cny ?? 0).toFixed(2)}
                  </div>
                </div>
                <div className='bg-muted/40 rounded-xl p-3'>
                  <span className='text-muted-foreground text-xs'>
                    {t('mySite.kpi.turnover')}
                  </span>
                  <div className='mt-1 text-lg font-bold tabular-nums'>
                    ¥{site.total_gross_turnover_cny.toFixed(2)}
                  </div>
                </div>
                <div className='bg-muted/40 rounded-xl p-3'>
                  <span className='text-muted-foreground text-xs'>
                    {t('mySite.kpi.customers')}
                  </span>
                  <div className='mt-1 text-lg font-bold tabular-nums'>
                    {data.customer_count ?? 0}
                  </div>
                </div>
              </div>

              <div className='bg-primary/5 border-primary/20 space-y-2 rounded-xl border p-3.5 text-xs'>
                <div className='flex items-center justify-between font-semibold'>
                  <span className='inline-flex items-center gap-1.5'>
                    <Trophy className='text-primary size-4' aria-hidden='true' />
                    {site.fee_rebated
                      ? t('mySite.milestone.completed', {
                          fee: site.opening_fee_cny,
                        })
                      : t('mySite.milestone.progressLabel', {
                          current: site.total_gross_turnover_cny.toFixed(0),
                          target: site.rebate_target_cny,
                          fee: site.opening_fee_cny,
                        })}
                  </span>
                  <span className='tabular-nums'>{rebatePct}%</span>
                </div>
                <Progress value={rebatePct} />
              </div>
            </CardContent>
          </Card>

          <Tabs defaultValue='branding' className='space-y-4'>
            <TabsList>
              <TabsTrigger value='branding'>
                {t('mySite.tabs.branding')}
              </TabsTrigger>
              <TabsTrigger value='cards'>{t('mySite.tabs.cards')}</TabsTrigger>
              <TabsTrigger value='ledger'>
                {t('mySite.tabs.ledger')}
              </TabsTrigger>
            </TabsList>

            <TabsContent value='branding'>
              <Card className='rounded-2xl py-0'>
                <CardContent className='space-y-5 p-5 sm:p-6'>
                  <div className='bg-muted/35 space-y-3 rounded-xl p-4'>
                    <div className='flex flex-wrap items-center justify-between gap-2 text-sm'>
                      <span className='font-semibold'>
                        {t('mySite.settings.markupLabel')}:{' '}
                        <strong className='text-primary tabular-nums'>
                          {markupRatio.toFixed(2)}x
                        </strong>
                      </span>
                      <span className='text-xs text-emerald-600 dark:text-emerald-400'>
                        {t('mySite.settings.estMarginLabel', {
                          pct: estMarginPct,
                        })}
                      </span>
                    </div>
                    <Slider
                      value={[Math.round(markupRatio * 100)]}
                      min={100}
                      max={250}
                      step={5}
                      onValueChange={(v) => {
                        const raw = Array.isArray(v) ? v[0] : v
                        if (typeof raw === 'number') setMarkupRatio(raw / 100)
                      }}
                    />
                  </div>

                  <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
                    <div className='space-y-1.5'>
                      <Label>{t('agentJoin.form.siteNameLabel')}</Label>
                      <Input
                        value={siteName}
                        onChange={(e) => setSiteName(e.target.value)}
                      />
                    </div>
                    <div className='space-y-1.5'>
                      <Label>{t('agentJoin.form.logoLabel')}</Label>
                      <Input
                        value={logoUrl}
                        onChange={(e) => setLogoUrl(e.target.value)}
                        placeholder='https://example.com/logo.png'
                      />
                    </div>
                  </div>

                  <div className='grid grid-cols-1 gap-4 sm:grid-cols-3'>
                    <div className='space-y-1.5'>
                      <Label>{t('agentJoin.form.wechatLabel')}</Label>
                      <Input
                        value={wechat}
                        onChange={(e) => setWechat(e.target.value)}
                      />
                    </div>
                    <div className='space-y-1.5'>
                      <Label>{t('agentJoin.form.emailLabel')}</Label>
                      <Input
                        value={email}
                        onChange={(e) => setEmail(e.target.value)}
                      />
                    </div>
                    <div className='space-y-1.5'>
                      <Label>{t('mySite.settings.customDomainLabel')}</Label>
                      <Input
                        value={customDomain}
                        disabled={!site.allow_custom_domain}
                        onChange={(e) => setCustomDomain(e.target.value)}
                        placeholder={
                          site.allow_custom_domain
                            ? 'ai.yourdomain.com'
                            : t('mySite.settings.upgradeProHint')
                        }
                      />
                    </div>
                  </div>

                  <div className='space-y-1.5'>
                    <Label>{t('mySite.settings.noticeLabel')}</Label>
                    <Textarea
                      rows={4}
                      value={notice}
                      onChange={(e) => setNotice(e.target.value)}
                    />
                  </div>

                  <div className='flex items-center justify-between rounded-xl border p-3.5'>
                    <div className='space-y-0.5 text-xs'>
                      <div className='font-semibold'>
                        {t('mySite.settings.onlineTopupTitle')}
                      </div>
                      <div className='text-muted-foreground'>
                        {t('mySite.settings.onlineTopupDesc')}
                      </div>
                    </div>
                    <Switch
                      checked={onlineTopup}
                      onCheckedChange={setOnlineTopup}
                    />
                  </div>

                  <div className='flex justify-end'>
                    <Button
                      onClick={() => saveMutation.mutate()}
                      disabled={saveMutation.isPending}
                    >
                      {saveMutation.isPending ? (
                        <Loader2 className='mr-2 size-4 animate-spin' />
                      ) : null}
                      {t('Save')}
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value='cards'>
              <CardsPlaybookTab
                site={site}
                fullSubdomain={fullDomain}
                ownerWalletCNY={data.owner_wallet_cny ?? 0}
                cards={data.cards ?? []}
              />
            </TabsContent>

            <TabsContent value='ledger'>
              <Card className='rounded-2xl py-0'>
                <CardContent className='space-y-2.5 p-5 sm:p-6'>
                  {(data.ledgers ?? []).length === 0 ? (
                    <p className='text-muted-foreground text-center text-sm'>
                      {t('mySite.ledger.empty')}
                    </p>
                  ) : (
                    (data.ledgers ?? []).map((row) => {
                      let amountPrefix = ''
                      if (
                        row.event_type === 'card_mint' ||
                        row.event_type === 'profit_to_balance' ||
                        row.event_type === 'profit_to_withdraw'
                      ) {
                        amountPrefix = '-'
                      } else if (
                        row.event_type === 'card_refund' ||
                        row.event_type === 'online_split' ||
                        row.event_type === 'milestone_rebate'
                      ) {
                        amountPrefix = '+'
                      }
                      return (
                        <div
                          key={row.id}
                          className='border-border flex flex-wrap items-center justify-between gap-2 rounded-xl border px-4 py-3 text-xs'
                        >
                          <div>
                            <div className='font-semibold'>{row.note}</div>
                            <div className='text-muted-foreground mt-0.5'>
                              {row.event_type} ·{' '}
                              {new Date(row.created_at * 1000).toLocaleString()}
                            </div>
                          </div>
                          <div className='font-mono font-bold tabular-nums'>
                            {amountPrefix}¥{row.gross_amount_cny.toFixed(2)}
                          </div>
                        </div>
                      )
                    })
                  )}
                </CardContent>
              </Card>
            </TabsContent>
          </Tabs>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
