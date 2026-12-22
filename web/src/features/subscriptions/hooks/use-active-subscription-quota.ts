import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'

import { getSelfSubscriptionFull } from '../api'

export function useActiveSubscriptionQuota(enabled: boolean) {
  const query = useQuery({
    queryKey: ['subscriptions', 'self'],
    queryFn: getSelfSubscriptionFull,
    enabled,
    staleTime: 60 * 1000,
  })

  const activeSubscriptionQuota = useMemo(() => {
    const subs = query.data?.success ? (query.data.data?.subscriptions ?? []) : []
    return subs.reduce((sum, item) => {
      const total = Number(item.subscription?.amount_total ?? 0)
      const used = Number(item.subscription?.amount_used ?? 0)
      return sum + Math.max(0, total - used)
    }, 0)
  }, [query.data])

  return {
    activeSubscriptionQuota,
    hasActiveSubscription: activeSubscriptionQuota > 0,
    isLoading: enabled && query.isPending,
  }
}
