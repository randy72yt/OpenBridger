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
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Globe, Percent, Store, TrendingUp } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { useStatus } from '@/hooks/use-status'

import { ScrollReveal } from '../scroll-reveal'

export function PartnerCtaSection() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const statusRecord = status as Record<string, unknown> | null
  const isPartnerSubsite = Boolean(
    statusRecord?.virtual_subsite || statusRecord?.agent_site_mode
  )
  const agentProgramEnabled = Boolean(status?.agent_program?.enabled)

  if (isPartnerSubsite || !agentProgramEnabled) {
    return null
  }

  return (
    <section className='ob-section-bg relative z-10 py-10 sm:py-14'>
      <div className='mx-auto max-w-[92rem] px-4 sm:px-6 lg:px-8'>
        <ScrollReveal>
          <Card className='ob-card-featured relative overflow-hidden rounded-3xl p-6 shadow-none sm:p-10'>
            <div
              className='ob-subtle-grid pointer-events-none absolute inset-0'
              aria-hidden='true'
            />
            <div className='relative grid grid-cols-1 items-center gap-8 lg:grid-cols-12'>
              <div className='lg:col-span-8'>
                <div className='ob-chip-primary mb-3 inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-semibold'>
                  <Store className='size-3.5' aria-hidden='true' />
                  <span>{t('AI Gateway Partner Program')}</span>
                </div>
                <h2 className='ob-serif-heading text-foreground text-2xl font-bold tracking-tight sm:text-3xl'>
                  {t(
                    'Have a developer community or team? Launch your own branded AI gateway in 3 minutes'
                  )}
                </h2>
                <p className='text-muted-foreground mt-3 max-w-3xl text-sm leading-relaxed sm:text-base'>
                  {t(
                    'Zero servers and zero maintenance. Bind your own domain, customize your brand and retail pricing, and source all 200+ frontier models at wholesale discounts starting from 25% off.'
                  )}
                </p>

                <div className='mt-5 flex flex-wrap items-center gap-2.5'>
                  <span className='ob-chip-primary inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium'>
                    <Percent className='size-3.5' aria-hidden='true' />
                    {t('Wholesale rates from 25% off')}
                  </span>
                  <span className='ob-chip-primary inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium'>
                    <Globe className='size-3.5' aria-hidden='true' />
                    {t('Custom domain ready in 3 minutes')}
                  </span>
                  <span className='ob-chip-primary inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium'>
                    <TrendingUp className='size-3.5' aria-hidden='true' />
                    {t('100% retail pricing autonomy & recurring margin')}
                  </span>
                </div>
              </div>

              <div className='flex flex-col items-start gap-3 lg:col-span-4 lg:items-end'>
                <Button
                  size='lg'
                  className='ob-btn-primary group h-12 rounded-full px-7 text-sm font-semibold'
                  render={<Link to='/agent-join' />}
                >
                  <span>{t('Explore Partner Plans')}</span>
                  <ArrowUpRight
                    className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:-translate-y-0.5'
                    aria-hidden='true'
                  />
                </Button>
                <p className='text-muted-foreground text-xs'>
                  {t('Pilot tiers start from ¥98 · Instant automated provisioning')}
                </p>
              </div>
            </div>
          </Card>
        </ScrollReveal>
      </div>
    </section>
  )
}
