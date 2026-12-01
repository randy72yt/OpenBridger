export type AgentPlanCode = 'pilot_98' | 'pro_198'

export type AgentApplicationStatus =
  | 'pending_review'
  | 'approved_unpaid'
  | 'paid_provisioning'
  | 'active'
  | 'rejected'
  | 'suspended'

export interface AgentPlanOption {
  code: AgentPlanCode
  price_cny: number
  hosted_months: number
  discount_ratio: number
  group_name: string
}

export interface AgentProgramSummary {
  enabled: boolean
  subdomain_base: string
  renewal_monthly_cny: number
  rebate_ratio: number
  min_withdrawal_cny: number
  payment_instruction?: string
  plans: AgentPlanOption[]
}

export interface AgentApplication {
  id: number
  user_id: number
  username: string
  plan_code: AgentPlanCode
  site_name: string
  subdomain_slug: string
  logo_url: string
  contact_wechat: string
  contact_email: string
  promotion_channel: string
  agreed_terms: boolean
  status: AgentApplicationStatus
  amount_cny: number
  wholesale_group: string
  review_note: string
  payment_ref: string
  site_url: string
  admin_username: string
  hosted_expire_at: number
  reviewed_by: number
  reviewed_at: number
  created_at: number
  updated_at: number
}

export interface SubdomainCheckResult {
  valid: boolean
  available: boolean
  slug: string
  full_domain?: string
  reason: string
}

export interface AffRebateLogItem {
  id: number
  trade_no: string
  invitee_masked: string
  payment_provider: string
  source_quota: number
  rebate_ratio: number
  rebate_quota: number
  created_at: number
}

export type AffWithdrawalStatus = 'pending' | 'paid' | 'rejected'

export interface AffWithdrawalItem {
  id: number
  user_id: number
  username: string
  quota_amount: number
  estimated_cny: number
  payout_channel: 'alipay' | 'wechat'
  payee_name: string
  payee_account: string
  user_note: string
  status: AffWithdrawalStatus
  admin_note: string
  transfer_ref: string
  handled_at: number
  created_at: number
}

export interface SelfAffOverview {
  aff_quota: number
  aff_history_quota: number
  aff_count: number
  estimated_cny_available: number
  rebate_ratio: number
  min_withdrawal_cny: number
  min_withdrawal_quota: number
  rebate_logs: AffRebateLogItem[]
  withdrawals: AffWithdrawalItem[]
}
