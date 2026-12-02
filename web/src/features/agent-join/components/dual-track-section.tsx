import { Check, Crown, Rocket, Server, Share2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

import type { AgentPlanCode, AgentProgramSummary } from '../types'

export interface DualTrackSectionProps {
  program: AgentProgramSummary
  isAuthenticated: boolean
  hasExistingSite: boolean
  hasExistingApplication: boolean
  onStartTrackA: () => void
  onSelectPaidPlan: (planCode: AgentPlanCode) => void
  onOpenMySite: () => void
}

export function DualTrackSection(props: DualTrackSectionProps) {
  const { t } = useTranslation()
  const rebatePct = Math.round(props.program.rebate_ratio * 100)
  const campusPlan = props.program.plans.find((p) => p.code === 'pilot_98')
  const proPlan = props.program.plans.find((p) => p.code === 'pro_198')
  const privPlan = props.program.plans.find((p) => p.code === 'private_1280')

  const campusPrice = campusPlan?.price_cny ?? 98
  const campusDisc = ((campusPlan?.discount_ratio ?? 0.85) * 10).toFixed(1)
  const campusTarget = campusPlan?.rebate_target_cny ?? 1000

  const proPrice = proPlan?.price_cny ?? 198
  const proDisc = ((proPlan?.discount_ratio ?? 0.8) * 10).toFixed(1)
  const proTarget = proPlan?.rebate_target_cny ?? 2000

  const privPrice = privPlan?.price_cny ?? 980
  const privOrig = privPlan?.original_price_cny ?? 1280
  const privDisc = ((privPlan?.discount_ratio ?? 0.75) * 10).toFixed(1)

  const getSiteActionLabel = (defaultKey: string): string => {
    if (!props.isAuthenticated) {
      return t('agentJoin.tracks.site.ctaSignIn')
    }
    if (props.hasExistingSite) {
      return t('agentJoin.tracks.site.ctaOpenWorkspace')
    }
    if (props.hasExistingApplication) {
      return t('agentJoin.tracks.site.ctaViewProgress')
    }
    return t(defaultKey)
  }

  return (
    <section
      id='partner-tracks'
      className='relative mx-auto max-w-7xl scroll-mt-24 px-4 py-10 sm:px-6 sm:py-14 lg:px-8'
    >
      <div className='mx-auto max-w-3xl text-center'>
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

      <div className='mt-10 grid grid-cols-1 gap-5 md:grid-cols-2 xl:grid-cols-4'>
        {/* Tier 1: ¥0 Referral Promoter */}
        <Card className='ob-card flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-6'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-2'>
                <div className='ob-chip-primary flex size-10 items-center justify-center rounded-2xl'>
                  <Share2 className='size-4.5' aria-hidden='true' />
                </div>
                <Badge variant='secondary' className='rounded-full text-xs'>
                  {t('agentJoin.tracks.referral.badge')}
                </Badge>
              </div>
              <div>
                <h3 className='text-foreground text-lg font-bold'>
                  {t('agentJoin.tracks.referral.title')}
                </h3>
                <div className='mt-2 flex items-baseline gap-1.5'>
                  <span className='text-3xl font-extrabold tabular-nums'>
                    ¥0
                  </span>
                  <span className='text-muted-foreground text-xs'>
                    / {t('agentJoin.plans.forever')}
                  </span>
                </div>
              </div>
              <ul className='space-y-2 text-xs leading-relaxed'>
                {[
                  t('agentJoin.tracks.referral.point1'),
                  t('agentJoin.tracks.referral.point2', { pct: rebatePct }),
                  t('agentJoin.tracks.referral.point3', {
                    minCny: props.program.min_withdrawal_cny,
                  }),
                  t('agentJoin.tracks.referral.point4'),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2'>
                    <Check
                      className='text-primary mt-0.5 size-3.5 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>
            <Button
              variant='outline'
              className='ob-btn-secondary h-10 w-full rounded-full text-xs font-semibold'
              onClick={props.onStartTrackA}
            >
              {props.isAuthenticated
                ? t('agentJoin.tracks.referral.ctaAuthed')
                : t('agentJoin.tracks.referral.ctaGuest')}
            </Button>
          </CardContent>
        </Card>

        {/* Tier 2: ¥98/yr Cloud Sub-site Campus Edition */}
        <Card className='ob-card flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-6'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-2'>
                <div className='ob-chip-primary flex size-10 items-center justify-center rounded-2xl'>
                  <Rocket className='size-4.5' aria-hidden='true' />
                </div>
                <Badge variant='outline' className='rounded-full text-xs'>
                  {t('agentJoin.plans.zeroServerBadge')}
                </Badge>
              </div>
              <div>
                <h3 className='text-foreground text-lg font-bold'>
                  {t('agentJoin.plans.pilotTitle')}
                </h3>
                <div className='mt-2 flex items-baseline gap-1.5'>
                  <span className='text-3xl font-extrabold tabular-nums'>
                    ¥{campusPrice}
                  </span>
                  <span className='text-muted-foreground text-xs'>
                    / {t('agentJoin.plans.perYear')}
                  </span>
                </div>
                <div className='text-primary mt-1 text-xs font-semibold'>
                  {t('agentJoin.plans.rebateBetTag', {
                    target: campusTarget,
                    fee: campusPrice,
                  })}
                </div>
              </div>
              <ul className='space-y-2 text-xs leading-relaxed'>
                {[
                  t('agentJoin.plans.campusPoint1', {
                    domain: props.program.subdomain_base,
                  }),
                  t('agentJoin.plans.campusPoint2', { discount: campusDisc }),
                  t('agentJoin.plans.campusPoint3'),
                  t('agentJoin.plans.campusPoint4'),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2'>
                    <Check
                      className='text-primary mt-0.5 size-3.5 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>
            <Button
              variant='outline'
              className='ob-btn-secondary h-10 w-full rounded-full text-xs font-semibold'
              onClick={() =>
                props.hasExistingSite
                  ? props.onOpenMySite()
                  : props.onSelectPaidPlan('pilot_98')
              }
            >
              {getSiteActionLabel('agentJoin.plans.applyCampusBtn')}
            </Button>
          </CardContent>
        </Card>

        {/* Tier 3: ¥198/yr Cloud Sub-site Pro White-label (Featured!) */}
        <Card className='ob-card border-primary/50 relative flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-6'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-2'>
                <div className='ob-chip-primary flex size-10 items-center justify-center rounded-2xl'>
                  <Crown className='size-4.5' aria-hidden='true' />
                </div>
                <Badge className='rounded-full text-xs'>
                  {t('agentJoin.plans.mostPopularBadge')}
                </Badge>
              </div>
              <div>
                <h3 className='text-foreground text-lg font-bold'>
                  {t('agentJoin.plans.proTitle')}
                </h3>
                <div className='mt-2 flex items-baseline gap-1.5'>
                  <span className='text-3xl font-extrabold tabular-nums'>
                    ¥{proPrice}
                  </span>
                  <span className='text-muted-foreground text-xs'>
                    / {t('agentJoin.plans.perYear')}
                  </span>
                </div>
                <div className='text-primary mt-1 text-xs font-semibold'>
                  {t('agentJoin.plans.rebateBetTag', {
                    target: proTarget,
                    fee: proPrice,
                  })}
                </div>
              </div>
              <ul className='space-y-2 text-xs leading-relaxed'>
                {[
                  t('agentJoin.plans.proPoint1', {
                    discount: proDisc,
                    gold: (props.program.gold_tier_discount_ratio * 10).toFixed(
                      1
                    ),
                  }),
                  t('agentJoin.plans.proPoint2'),
                  t('agentJoin.plans.proPoint3'),
                  t('agentJoin.plans.proPoint4'),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2'>
                    <Check
                      className='text-primary mt-0.5 size-3.5 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>
            <Button
              className='ob-btn-primary h-10 w-full rounded-full text-xs font-semibold'
              onClick={() =>
                props.hasExistingSite
                  ? props.onOpenMySite()
                  : props.onSelectPaidPlan('pro_198')
              }
            >
              {getSiteActionLabel('agentJoin.tracks.site.ctaApply')}
            </Button>
          </CardContent>
        </Card>

        {/* Tier 4: ¥980 Early-Bird (¥1,280) Private Server Turnkey + Coaching */}
        <Card className='ob-card flex h-full flex-col rounded-3xl py-0 shadow-none'>
          <CardContent className='flex h-full flex-col justify-between gap-6 p-6'>
            <div className='space-y-4'>
              <div className='flex items-center justify-between gap-2'>
                <div className='ob-chip-primary flex size-10 items-center justify-center rounded-2xl'>
                  <Server className='size-4.5' aria-hidden='true' />
                </div>
                <Badge variant='secondary' className='rounded-full text-xs'>
                  {t('agentJoin.plans.privateBadge')}
                </Badge>
              </div>
              <div>
                <h3 className='text-foreground text-lg font-bold'>
                  {t('agentJoin.plans.privateTitle')}
                </h3>
                <div className='mt-2 flex items-baseline gap-2'>
                  <span className='text-3xl font-extrabold tabular-nums'>
                    ¥{privPrice}
                  </span>
                  <span className='text-muted-foreground text-xs line-through tabular-nums'>
                    ¥{privOrig}
                  </span>
                </div>
                <div className='text-muted-foreground mt-1 text-xs'>
                  {t('agentJoin.plans.privateSubtitle', {
                    flagship: props.program.private_flagship_cny,
                  })}
                </div>
              </div>
              <ul className='space-y-2 text-xs leading-relaxed'>
                {[
                  t('agentJoin.plans.privatePoint1'),
                  t('agentJoin.plans.privatePoint2', { discount: privDisc }),
                  t('agentJoin.plans.privatePoint3'),
                  t('agentJoin.plans.privatePoint4', {
                    maint: props.program.private_maint_yearly_cny,
                  }),
                ].map((line) => (
                  <li key={line} className='flex items-start gap-2'>
                    <Check
                      className='text-primary mt-0.5 size-3.5 shrink-0'
                      aria-hidden='true'
                    />
                    <span className='text-muted-foreground'>{line}</span>
                  </li>
                ))}
              </ul>
            </div>
            <Button
              variant='outline'
              className='ob-btn-secondary h-10 w-full rounded-full text-xs font-semibold'
              onClick={() => props.onSelectPaidPlan('private_1280')}
            >
              {props.isAuthenticated
                ? t('agentJoin.plans.applyPrivateBtn')
                : t('agentJoin.tracks.site.ctaSignIn')}
            </Button>
          </CardContent>
        </Card>
      </div>
    </section>
  )
}
