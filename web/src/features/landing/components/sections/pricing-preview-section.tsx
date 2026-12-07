/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { Link, useNavigate } from '@tanstack/react-router'
import {
  ArrowRight,
  ArrowUpRight,
  Coins,
  Flame,
  ShieldCheck,
  Sparkles,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { PricingTable } from '@/features/pricing/components/pricing-table'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { useStatus } from '@/hooks/use-status'
import { useAuthStore } from '@/stores/auth-store'

import { ScrollReveal } from '../scroll-reveal'

export function PricingPreviewSection() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { status } = useStatus()
  const user = useAuthStore((s) => s.auth.user)
  const isAuthenticated = Boolean(user)
  const { models, isLoading, error, refetch } = usePricingData()
  const statusRecord = status as Record<string, unknown> | null
  const isPartnerSubsite = Boolean(
    statusRecord?.virtual_subsite || statusRecord?.agent_site_mode
  )
  const showMainSitePromos = Boolean(status) && !isPartnerSubsite
  const conversionTarget = isAuthenticated ? '/wallet' : '/sign-up'

  return (
    <section className='ob-section-bg relative z-10 py-20 sm:py-28'>
      <div className='mx-auto max-w-[92rem] px-4 sm:px-6 lg:px-8'>
        <ScrollReveal className='flex flex-col items-start justify-between gap-6 md:flex-row md:items-end'>
          <div className='max-w-2xl'>
            <div className='ob-chip-primary mb-3 inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-semibold'>
              <Coins className='size-3.5' />
              <span>{t('landing.pricing.eyebrow')}</span>
            </div>
            <h2 className='ob-serif-heading text-2xl font-bold tracking-tight sm:text-4xl'>
              {t('landing.pricing.title')}
            </h2>
            <p className='text-muted-foreground mt-3 text-sm leading-relaxed sm:text-base'>
              {t('landing.pricing.description')}
            </p>
          </div>
          <Button
            variant='outline'
            className='ob-btn-secondary group shrink-0 rounded-xl px-5'
            render={<Link to='/pricing' />}
          >
            <span>{t('landing.pricing.exploreAll')}</span>
            <ArrowRight className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5' />
          </Button>
        </ScrollReveal>

        {/* Commercial Plans & Routing Highlights */}
        {!showMainSitePromos ? (
          <ScrollReveal
            delay={0.08}
            className='mt-10 grid grid-cols-1 gap-4 md:grid-cols-3'
          >
            <Card className='ob-card ob-card-interactive rounded-2xl py-0 shadow-none'>
              <CardHeader className='p-5 pb-2'>
                <div className='flex items-center justify-between'>
                  <span className='ob-mono text-xs font-semibold'>
                    1.0x Standard
                  </span>
                  <Badge
                    variant='secondary'
                    className='ob-chip-primary text-[11px]'
                  >
                    {t('Never Expires')}
                  </Badge>
                </div>
                <h3 className='mt-1 text-base font-semibold'>
                  {t('Permanent Pay-As-You-Go Pool')}
                </h3>
              </CardHeader>
              <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                {t(
                  'Top up or redeem credits on demand with transparent token billing. Unused principal stays valid permanently with zero monthly lock-in.'
                )}
              </CardContent>
            </Card>

            <Card className='ob-card-featured ob-card-interactive rounded-2xl py-0 shadow-none'>
              <CardHeader className='p-5 pb-2'>
                <div className='flex items-center justify-between'>
                  <span className='text-primary ob-mono flex items-center gap-1 text-xs font-semibold'>
                    <ShieldCheck className='size-3.5' aria-hidden='true' />
                    Multi-Upstream
                  </span>
                  <Badge className='ob-btn-primary text-[11px]'>
                    {t('High Availability')}
                  </Badge>
                </div>
                <h3 className='mt-1 text-base font-semibold'>
                  {t('Enterprise Failover Routing')}
                </h3>
              </CardHeader>
              <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                {t(
                  'Unified OpenAI, Anthropic, and Gemini wire protocols with automatic upstream health checks and sub-second failover.'
                )}
              </CardContent>
            </Card>

            <Card className='ob-card ob-card-interactive rounded-2xl py-0 shadow-none'>
              <CardHeader className='p-5 pb-2'>
                <div className='flex items-center justify-between'>
                  <span className='ob-mono flex items-center gap-1 text-xs font-semibold'>
                    <Zap className='text-primary size-3.5' aria-hidden='true' />
                    1.5x Turbo
                  </span>
                  <Badge
                    variant='secondary'
                    className='ob-chip-primary text-[11px]'
                  >
                    {t('Priority Queue')}
                  </Badge>
                </div>
                <h3 className='mt-1 text-base font-semibold'>
                  {t('Turbo Enterprise Express Lane')}
                </h3>
              </CardHeader>
              <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                {t(
                  'Dedicated low-congestion priority scheduling for production services and heavy Cursor or Claude Code engineering sessions.'
                )}
              </CardContent>
            </Card>
          </ScrollReveal>
        ) : (
          <ScrollReveal
            delay={0.08}
            className='mt-10 grid grid-cols-1 gap-4 md:grid-cols-3'
          >
            <Link
              to={conversionTarget}
              className='group block rounded-2xl focus-visible:outline-none'
            >
              <Card className='ob-card ob-card-interactive flex h-full flex-col justify-between rounded-2xl py-0 shadow-none'>
                <div>
                  <CardHeader className='p-5 pb-2'>
                    <div className='flex items-center justify-between gap-2'>
                      <span className='text-primary ob-mono inline-flex items-center gap-1 text-xs font-bold'>
                        <Flame className='size-3.5' aria-hidden='true' />
                        ¥9.9 → ¥20
                      </span>
                      <Badge
                        variant='secondary'
                        className='ob-chip-primary text-[11px]'
                      >
                        {t('Limit 1 / Account')}
                      </Badge>
                    </div>
                    <h3 className='mt-1 text-base font-semibold'>
                      {t('¥9.9 Newcomer Icebreaker Pack')}
                    </h3>
                  </CardHeader>
                  <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                    {t(
                      'Get ¥20 full-model credits for ¥9.9 (7-day access to Claude, GPT, and Gemini) and permanently unlock the daily check-in credit bonus.'
                    )}
                  </CardContent>
                </div>
                <div className='text-primary flex items-center gap-1 px-5 pb-4 text-xs font-semibold'>
                  <span>{t('Claim ¥20 for ¥9.9')}</span>
                  <ArrowUpRight
                    className='size-3.5 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:-translate-y-0.5'
                    aria-hidden='true'
                  />
                </div>
              </Card>
            </Link>

            <Link
              to={conversionTarget}
              className='group block rounded-2xl focus-visible:outline-none'
            >
              <Card className='ob-card-featured ob-card-interactive flex h-full flex-col justify-between rounded-2xl py-0 shadow-none'>
                <div>
                  <CardHeader className='p-5 pb-2'>
                    <div className='flex items-center justify-between gap-2'>
                      <span className='text-primary ob-mono flex items-center gap-1 text-xs font-bold'>
                        <Sparkles className='size-3.5' aria-hidden='true' />
                        {t('From ¥39 / mo')}
                      </span>
                      <Badge className='ob-btn-primary text-[11px]'>
                        {t('Up to 57% Off')}
                      </Badge>
                    </div>
                    <h3 className='mt-1 text-base font-semibold'>
                      {t('Daily-Reset Coding Monthly Pass')}
                    </h3>
                  </CardHeader>
                  <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                    {t(
                      'Enjoy ¥78–¥390 monthly credits at up to 57% off. Quota refills automatically every midnight with seamless wallet overflow so Cursor and Claude Code never stall.'
                    )}
                  </CardContent>
                </div>
                <div className='text-primary flex items-center gap-1 px-5 pb-4 text-xs font-semibold'>
                  <span>{t('Unlock Coding Monthly Pass')}</span>
                  <ArrowUpRight
                    className='size-3.5 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:-translate-y-0.5'
                    aria-hidden='true'
                  />
                </div>
              </Card>
            </Link>

            <Link
              to={conversionTarget}
              className='group block rounded-2xl focus-visible:outline-none'
            >
              <Card className='ob-card ob-card-interactive flex h-full flex-col justify-between rounded-2xl py-0 shadow-none'>
                <div>
                  <CardHeader className='p-5 pb-2'>
                    <div className='flex items-center justify-between gap-2'>
                      <span className='ob-mono flex items-center gap-1 text-xs font-semibold'>
                        <Zap
                          className='text-primary size-3.5'
                          aria-hidden='true'
                        />
                        1.0x / 1.5x Turbo
                      </span>
                      <Badge
                        variant='secondary'
                        className='ob-chip-primary text-[11px]'
                      >
                        {t('+12% Corporate Bonus')}
                      </Badge>
                    </div>
                    <h3 className='mt-1 text-base font-semibold'>
                      {t('Permanent Wallet & Turbo 1.5x Lane')}
                    </h3>
                  </CardHeader>
                  <CardContent className='text-muted-foreground p-5 pt-1 text-xs leading-relaxed sm:text-sm'>
                    {t(
                      'Pay-as-you-go principal never expires. Switch critical workloads to the Turbo 1.5x express lane anytime, plus get +12% bonus credits on ¥200+ corporate transfers.'
                    )}
                  </CardContent>
                </div>
                <div className='text-primary flex items-center gap-1 px-5 pb-4 text-xs font-semibold'>
                  <span>{t('Top Up Permanent Credits')}</span>
                  <ArrowUpRight
                    className='size-3.5 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:-translate-y-0.5'
                    aria-hidden='true'
                  />
                </div>
              </Card>
            </Link>
          </ScrollReveal>
        )}

        {/* Live Model Square Preview Table */}
        <ScrollReveal delay={0.14} className='mt-6'>
          <Card className='ob-card overflow-hidden rounded-2xl py-0 shadow-none'>
            {error && !models.length ? (
              <ErrorState onRetry={() => void refetch()} />
            ) : (
              <PricingTable
                models={models.slice(0, 5)}
                isLoading={isLoading}
                showPagination={false}
                onModelClick={(name) =>
                  navigate({ to: '/pricing', search: { search: name } })
                }
              />
            )}
          </Card>
        </ScrollReveal>
      </div>
    </section>
  )
}
