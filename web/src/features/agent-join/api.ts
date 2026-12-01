import { api } from '@/lib/api'

import type {
  AffWithdrawalItem,
  AgentApplication,
  AgentPlanCode,
  AgentProgramSummary,
  SelfAffOverview,
  SubdomainCheckResult,
} from './types'

interface ApiEnvelope<T> {
  success: boolean
  message?: string
  data?: T
}

export interface SubmitAgentApplicationPayload {
  plan_code: AgentPlanCode
  site_name: string
  subdomain_slug: string
  logo_url?: string
  contact_wechat?: string
  contact_email?: string
  promotion_channel: string
  agreed_terms: boolean
}

export async function getAgentProgramSummary(): Promise<
  ApiEnvelope<AgentProgramSummary>
> {
  const res = await api.get('/api/agent/program')
  return res.data
}

export async function checkAgentSubdomain(
  slug: string
): Promise<ApiEnvelope<SubdomainCheckResult>> {
  const res = await api.get('/api/agent/check-subdomain', {
    params: { slug },
  })
  return res.data
}

export async function getSelfAgentApplication(): Promise<
  ApiEnvelope<{
    application: AgentApplication | null
    program: AgentProgramSummary
  }>
> {
  const res = await api.get('/api/agent/applications/self')
  return res.data
}

export async function submitAgentApplication(
  payload: SubmitAgentApplicationPayload
): Promise<ApiEnvelope<AgentApplication>> {
  const res = await api.post('/api/agent/applications', payload)
  return res.data
}

export async function getSelfAffOverview(): Promise<
  ApiEnvelope<SelfAffOverview>
> {
  const res = await api.get('/api/user/aff/overview')
  return res.data
}

export interface CreateAffWithdrawalPayload {
  quota_amount: number
  payout_channel: 'alipay' | 'wechat'
  payee_name: string
  payee_account: string
  user_note?: string
}

export async function createSelfAffWithdrawal(
  payload: CreateAffWithdrawalPayload
): Promise<ApiEnvelope<AffWithdrawalItem>> {
  const res = await api.post('/api/user/aff/withdrawals', payload)
  return res.data
}

export interface PaginatedList<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export async function adminListAgentApplications(params: {
  p?: number
  page_size?: number
  status?: string
  keyword?: string
}): Promise<ApiEnvelope<PaginatedList<AgentApplication>>> {
  const res = await api.get('/api/agent/admin/applications', { params })
  return res.data
}

export interface AdminUpdateAgentApplicationPayload {
  status: string
  review_note?: string
  payment_ref?: string
  site_url?: string
  admin_username?: string
  assign_user_group?: boolean
  wholesale_group?: string
}

export async function adminUpdateAgentApplication(
  id: number,
  payload: AdminUpdateAgentApplicationPayload
): Promise<ApiEnvelope<AgentApplication>> {
  const res = await api.patch(`/api/agent/admin/applications/${id}`, payload)
  return res.data
}

export async function adminListAffWithdrawals(params: {
  p?: number
  page_size?: number
  status?: string
}): Promise<ApiEnvelope<PaginatedList<AffWithdrawalItem>>> {
  const res = await api.get('/api/agent/admin/withdrawals', { params })
  return res.data
}

export async function adminReviewAffWithdrawal(
  id: number,
  payload: {
    status: 'paid' | 'rejected'
    transfer_ref?: string
    admin_note?: string
  }
): Promise<ApiEnvelope<AffWithdrawalItem>> {
  const res = await api.patch(`/api/agent/admin/withdrawals/${id}`, payload)
  return res.data
}
