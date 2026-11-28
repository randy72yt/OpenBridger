import { Check, Share2, Store } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

import type { AgentProgramSummary } from '../types'

export interface DualTrackSectionProps {
  program: AgentProgramSummary
  isAuthenticated: boolean
  hasExistingApplication: boolean
  onStartTrackA: () => void
  onOpenApplication: () => void
}

export function DualTrackSection(props: DualTrackSectionProps) {
  const { t } = useTranslation()
  const rebatePct = Math.round(props.program.rebate_ratio * 100)
  const pilotPlan = props.program.plans.find((p) => p.code === 'pilot_98')
  const proPlan = props.program.plans.find((p) => p.code === 'pro_198')
  const pilotPrice = pilotPlan?.price_cny ?? 98
  const pilotMonths = pilotPlan?.hosted_months ?? 3
  const pilotDiscount = ((pilotPlan?.discount_ratio ?? 0.85) * 10).toFixed(1)
  const proPrice = proPlan?.price_cny ?? 198
  const proMonths = proPlan?.hosted_months ?? 6
  const proDiscount = ((proPlan?.discount_ratio ?? 0.8) * 10).toFixed(1)

  let trackBCtaLabel = t('agentJoin.tracks.site.ctaSignIn')
  if (props.isAuthenticated) {
    trackBCtaLabel = props.hasExistingApplication
      ? t('agentJoin.tracks.site.ctaViewProgress')
      : t('agentJoin.tracks.site.ctaApply')
  }

  const trackACtaLabel = props.isAuthenticated
    ? t('agentJoin.tracks.referral.ctaAuthed')
    : t('agentJoin.tracks.referral.ctaGuest')

  return (
    <section
      id='partner-tracks'
      className='relative mx-auto max-w-6xl scroll-mt-24 px-4 py-10 sm:px-6 sm:py-14 lg:px-8'
    >
      <div className='mx-auto max-w-2xl text-center'>
        <span className='ob-chip-primary inline-flex items-center gap-1.5 rounded-full px-3.5 py-1 text-xs font-semibold'>
          {t('agentJoin.tracks.eyebrow')}
        </span>
        <h2 className='ob-serif-heading text-foreground mt-4 text-3xl font-bold tracking-tight sm:text-4xl'>
          {t('agentJoin.tracks.title')}
        </h2>
        <p className='text-muted-foreground mt-3 text-sm leading-relaxed sm:text-base'>
          {t('agentJoin.tracks.subtitle')}
        </p>
      </div>

      <div className='mt-10 grid grid-cols-1 gap-6 lg:grid-cols-2'>
        {/* Track A: Zero-cost Referral Promoter */}
        <Card className='ob-card flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-7 sm:p-8'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-3'>
                <div className='ob-chip-primary flex size-11 items-center justify-center rounded-2xl'>
                  <Share2 className='size-5' aria-hidden='true' />
                </div>
                <Badge variant='secondary' className='rounded-full px-3 py-1'>
                  {t('agentJoin.tracks.referral.badge')}
                </Badge>
              </div>

              <div>
                <h3 className='text-foreground text-xl font-bold tracking-tight sm:text-2xl'>
                  {t('agentJoin.tracks.referral.title')}
                </h3>
                <p className='text-muted-foreground mt-1.5 text-sm leading-relaxed'>
                  {t('agentJoin.tracks.referral.desc')}
                </p>
              </div>

              <div className='bg-muted/40 rounded-2xl p-4'>
                <div className='text-foreground text-2xl font-bold tabular-nums'>
                  ¥0{' '}
                  <span className='text-muted-foreground text-sm font-normal'>
                    ·{' '}
                    {t('agentJoin.tracks.referral.rebateLabel', {
                      pct: rebatePct,
                    })}
                  </span>
                </div>
              </div>

              <ul className='space-y-2.5 text-sm'>
                {[
                  t('agentJoin.tracks.referral.point1'),
                  t('agentJoin.tracks.referral.point2', { pct: rebatePct }),
                  t('agentJoin.tracks.referral.point3', {
                    minCny: props.program.min_withdrawal_cny,
                  }),
                  t('agentJoin.tracks.referral.point4'),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2.5'>
                    <Check
                      className='text-primary mt-0.5 size-4 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>

            <Button
              variant='outline'
              size='lg'
              className='ob-btn-secondary h-11 w-full rounded-full font-semibold'
              onClick={props.onStartTrackA}
            >
              {trackACtaLabel}
            </Button>
          </CardContent>
        </Card>

        {/* Track B: Branded Partner Site */}
        <Card className='ob-card border-primary/35 flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-7 sm:p-8'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-3'>
                <div className='ob-chip-primary flex size-11 items-center justify-center rounded-2xl'>
                  <Store className='size-5' aria-hidden='true' />
                </div>
                <Badge className='rounded-full px-3 py-1'>
                  {t('agentJoin.tracks.site.badge')}
                </Badge>
              </div>

              <div>
                <h3 className='text-foreground text-xl font-bold tracking-tight sm:text-2xl'>
                  {t('agentJoin.tracks.site.title')}
                </h3>
                <p className='text-muted-foreground mt-1.5 text-sm leading-relaxed'>
                  {t('agentJoin.tracks.site.desc')}
                </p>
              </div>

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <div className='bg-muted/40 rounded-2xl p-3.5'>
                  <div className='text-muted-foreground text-xs font-medium'>
                    {t('agentJoin.plans.pilotTitle')}
                  </div>
                  <div className='text-foreground mt-1 text-xl font-bold tabular-nums'>
                    ¥{pilotPrice}
                  </div>
                  <div className='text-muted-foreground mt-0.5 text-xs'>
                    {t('agentJoin.plans.planSub', {
                      months: pilotMonths,
                      discount: pilotDiscount,
                    })}
                  </div>
                </div>
                <div className='bg-primary/8 border-primary/25 rounded-2xl border p-3.5'>
                  <div className='text-primary text-xs font-semibold'>
                    {t('agentJoin.plans.proTitle')}
                  </div>
                  <div className='text-foreground mt-1 text-xl font-bold tabular-nums'>
                    ¥{proPrice}
                  </div>
                  <div className='text-muted-foreground mt-0.5 text-xs'>
                    {t('agentJoin.plans.planSub', {
                      months: proMonths,
                      discount: proDiscount,
                    })}
                  </div>
                </div>
              </div>

              <ul className='space-y-2.5 text-sm'>
                {[
                  t('agentJoin.tracks.site.point1', {
                    domain: props.program.subdomain_base,
                  }),
                  t('agentJoin.tracks.site.point2'),
                  t('agentJoin.tracks.site.point3'),
                  t('agentJoin.tracks.site.point4', {
                    renewCny: props.program.renewal_monthly_cny,
                  }),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2.5'>
                    <Check
                      className='text-primary mt-0.5 size-4 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>

            <Button
              size='lg'
              className='ob-btn-primary h-11 w-full rounded-full font-semibold'
              onClick={props.onOpenApplication}
            >
              {trackBCtaLabel}
            </Button>
          </CardContent>
        </Card>
      </div>
    </section>
  )
}
