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
import { Gift, ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useStatus } from '@/hooks/use-status'

import { AuthLayout } from '../auth-layout'
import { TermsFooter } from '../components/terms-footer'
import { SignUpForm } from './components/sign-up-form'

export function SignUp() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const statusRecord = status as Record<string, unknown> | null
  const isPartnerSubsite = Boolean(
    statusRecord?.virtual_subsite || statusRecord?.agent_site_mode
  )
  const showMainSitePromos = Boolean(status) && !isPartnerSubsite

  return (
    <AuthLayout>
      <div className='w-full space-y-6'>
        <div className='space-y-2'>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('Create an account')}
          </h2>
          <p className='text-muted-foreground text-left text-sm sm:text-base'>
            {t('Already have an account?')}{' '}
            <Link
              to='/sign-in'
              className='hover:text-primary font-medium underline underline-offset-4'
            >
              {t('Sign in')}
            </Link>
            .
          </p>
        </div>

        {!showMainSitePromos ? (
          <div className='bg-muted/50 flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-xs leading-relaxed'>
            <ShieldCheck
              className='text-primary mt-0.5 size-4 shrink-0'
              aria-hidden='true'
            />
            <span className='text-muted-foreground'>
              {t(
                'Instant API access upon sign-up · 200+ frontier models · Pay-as-you-go credits never expire'
              )}
            </span>
          </div>
        ) : (
          <div className='border-primary/25 bg-primary/[0.06] flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-xs leading-relaxed'>
            <Gift
              className='text-primary mt-0.5 size-4 shrink-0'
              aria-hidden='true'
            />
            <div className='space-y-0.5'>
              <div className='text-foreground font-semibold'>
                {t('Newcomer perks unlocked upon sign-up')}
              </div>
              <div className='text-muted-foreground'>
                {t(
                  'First order ¥9.9 gets ¥20 full-model credits · Coding passes up to 57% off · Pay-as-you-go balance never expires'
                )}
              </div>
            </div>
          </div>
        )}

        <SignUpForm />

        <TermsFooter
          variant='sign-up'
          status={status}
          className='text-center'
        />
      </div>
    </AuthLayout>
  )
}
