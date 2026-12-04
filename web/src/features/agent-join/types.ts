export type AgentPlanCode = 'pilot_98' | 'pro_198' | 'private_1280'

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
  original_price_cny?: number
  billing_cycle?: 'yearly' | 'one_time'
  hosted_months: number
  discount_ratio: number
  rebate_target_cny?: number
  allow_custom_domain?: boolean
  white_label?: boolean
  self_server?: boolean
  group_name: string
}

export interface AgentProgramSummary {
  gateway_fee_ratio?: number
  enabled: boolean
  subdomain_base: string
  rebate_ratio: number
  min_withdrawal_cny: number
  silver_tier_threshold_cny: number
  gold_tier_threshold_cny: number
  gold_tier_discount_ratio: number
  private_flagship_cny: number
  private_maint_yearly_cny: number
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

export interface AgentSiteInfo {
  id: number
  owner_user_id: number
  owner_username: string
  application_id: number
  plan_code: AgentPlanCode
  subdomain_slug: string
  custom_domain: string
  site_name: string
  logo_url: string
  notice: string
  contact_wechat: string
  contact_email: string
  white_label: boolean
  allow_custom_domain: boolean
  support_online_topup: boolean
  wholesale_ratio: number
  retail_markup_ratio: number
  opening_fee_cny: number
  rebate_target_cny: number
  fee_rebated: boolean
  total_gross_turnover_cny: number
  profit_quota_balance: number
  total_profit_quota: number
  status: string
  expire_at: number
  created_at: number
}

export interface AgentSiteLedgerItem {
  id: number
  site_id: number
  event_type: string
  ref_no: string
  end_user_masked: string
  gross_amount_cny: number
  face_quota: number
  wholesale_cost_quota: number
  gateway_fee_quota: number
  net_profit_quota: number
  note: string
  created_at: number
}

export interface AgentSiteCardItem {
  id: number
  name: string
  key: string
  status: number
  quota: number
  wholesale_cost_quota: number
  trial_once: number
  created_time: number
  redeemed_time: number
  expired_time: number
}

export interface SelfAgentSiteWorkspace {
  has_site: boolean
  site?: AgentSiteInfo
  full_subdomain?: string
  owner_wallet_quota?: number
  owner_wallet_cny?: number
  profit_balance_cny?: number
  total_profit_cny?: number
  customer_count?: number
  cny_per_unit?: number
  quota_per_unit?: number
  ledgers?: AgentSiteLedgerItem[]
  cards?: AgentSiteCardItem[]
  program: AgentProgramSummary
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
