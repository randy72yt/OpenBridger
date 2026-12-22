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
import { ArrowRight, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { useActiveSubscriptionQuota } from '@/features/subscriptions/hooks/use-active-subscription-quota'
import { useStatus } from '@/hooks/use-status'
import { useAuthStore } from '@/stores/auth-store'

import { ApiKeysDialogs } from './components/api-keys-dialogs'
import { ApiKeysPrimaryButtons } from './components/api-keys-primary-buttons'
import { ApiKeysProvider } from './components/api-keys-provider'
import { ApiKeysTable } from './components/api-keys-table'

export function ApiKeys() {
  const { t } = useTranslation()
  const user = useAuthStore((s) => s.auth.user)
  const { status } = useStatus()
  const statusRecord = status as Record<string, unknown> | null
  const isPartnerSubsite = Boolean(
    statusRecord?.virtual_subsite || statusRecord?.agent_site_mode
  )
  const { activeSubscriptionQuota, isLoading: isSubscriptionLoading } =
    useActiveSubscriptionQuota(Boolean(user) && Boolean(status) && !isPartnerSubsite)
  const effectiveRemainQuota =
    Math.max(0, Number(user?.quota ?? 0)) + activeSubscriptionQuota
  const hasZeroQuota =
    Boolean(user) &&
    Boolean(status) &&
    !isSubscriptionLoading &&
    effectiveRemainQuota <= 0

  return (
    <ApiKeysProvider>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('API Keys')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <ApiKeysPrimaryButtons />
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          {hasZeroQuota && (
            <div className='border-primary/25 bg-primary/[0.06] mb-3 flex flex-col justify-between gap-2.5 rounded-xl border px-3.5 py-2.5 sm:flex-row sm:items-center'>
              <div className='flex items-center gap-2 text-xs'>
                <Sparkles
                  className='text-primary size-4 shrink-0'
                  aria-hidden='true'
                />
                <span className='text-foreground/90 font-medium'>
                  {isPartnerSubsite
                    ? t(
                        'API keys require active credits to process requests · Top up or redeem a code in Wallet (pay-as-you-go balance never expires)'
                      )
                    : t(
                        'API keys require active credits to process requests · First order ¥9.9 gets ¥20 credits, or unlock Coding passes at up to 57% off'
                      )}
                </span>
              </div>
              <Button
                size='sm'
                className='h-7 shrink-0 gap-1 rounded-lg px-3 text-xs'
                render={<Link to='/wallet' />}
              >
                <span>
                  {isPartnerSubsite
                    ? t('Go to Wallet')
                    : t('Activate Credits')}
                </span>
                <ArrowRight className='size-3.5' aria-hidden='true' />
              </Button>
            </div>
          )}
          <ApiKeysTable />
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <ApiKeysDialogs />
    </ApiKeysProvider>
  )
}
