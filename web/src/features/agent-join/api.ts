import { api } from '@/lib/api'

import type {
  AffWithdrawalItem,
  AgentApplication,
  AgentPlanCode,
  AgentProgramSummary,
  AgentSiteInfo,
  SelfAffOverview,
  SelfAgentSiteWorkspace,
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
    site?: AgentSiteInfo | null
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

export async function getSelfAgentSiteWorkspace(): Promise<
  ApiEnvelope<SelfAgentSiteWorkspace>
> {
  const res = await api.get('/api/agent/site/self')
  return res.data
}

export async function updateSelfAgentSiteWorkspace(payload: {
  site_name: string
  logo_url: string
  notice: string
  contact_wechat: string
  contact_email: string
  custom_domain: string
  retail_markup_ratio: number
  support_online_topup: boolean
}): Promise<ApiEnvelope<AgentSiteInfo>> {
  const res = await api.put('/api/agent/site/self', payload)
  return res.data
}

export async function mintSelfAgentSiteCards(payload: {
  name: string
  face_cny: number
  count: number
  trial_once: boolean
  expire_days: number
}): Promise<
  ApiEnvelope<{
    keys: string[]
    face_quota_per_card: number
    wholesale_cost_per_card: number
    total_wholesale_deducted: number
  }>
> {
  const res = await api.post('/api/agent/site/cards/mint', payload)
  return res.data
}

export async function refundSelfAgentSiteCard(
  id: number
): Promise<ApiEnvelope<{ refunded_quota: number; refunded_cny: number }>> {
  const res = await api.post(`/api/agent/site/cards/${id}/refund`)
  return res.data
}

export async function settleSelfAgentSiteProfit(
  target: 'wallet' | 'withdraw'
): Promise<ApiEnvelope<{ settled_quota: number; settled_cny: number }>> {
  const res = await api.post('/api/agent/site/profit/settle', { target })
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
