import { z } from 'zod'

import type { AgentProgramSummary } from '../types'

const SAFE_LOGO_REGEX = /^https:\/\/[^\s]+\.(png|jpg|jpeg|webp)$/i
const SUBDOMAIN_SLUG_REGEX = /^[a-z0-9]([a-z0-9-]{1,18}[a-z0-9])?$/

export const agentApplicationFormSchema = z
  .object({
    plan_code: z.enum(['pilot_98', 'pro_198', 'private_1280']),
    site_name: z
      .string()
      .trim()
      .min(2, 'agentJoin.form.errors.siteNameLength')
      .max(24, 'agentJoin.form.errors.siteNameLength'),
    subdomain_slug: z
      .string()
      .trim()
      .toLowerCase()
      .min(3, 'agentJoin.form.errors.subdomainFormat')
      .max(20, 'agentJoin.form.errors.subdomainFormat')
      .refine(
        (val) => SUBDOMAIN_SLUG_REGEX.test(val) && !val.includes('--'),
        'agentJoin.form.errors.subdomainFormat'
      ),
    logo_url: z
      .string()
      .trim()
      .max(512, 'agentJoin.form.errors.logoInvalid')
      .refine(
        (val) => val === '' || SAFE_LOGO_REGEX.test(val),
        'agentJoin.form.errors.logoInvalid'
      ),
    contact_wechat: z.string().trim().max(128),
    contact_email: z
      .string()
      .trim()
      .max(191)
      .refine(
        (val) => val === '' || /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(val),
        'agentJoin.form.errors.emailInvalid'
      ),
    promotion_channel: z
      .string()
      .trim()
      .min(4, 'agentJoin.form.errors.channelLength')
      .max(300, 'agentJoin.form.errors.channelLength'),
    agreed_terms: z
      .boolean()
      .refine((val) => val === true, 'agentJoin.form.errors.termsRequired'),
  })
  .refine(
    (data) =>
      data.contact_wechat.trim().length > 0 ||
      data.contact_email.trim().length > 0,
    {
      message: 'agentJoin.form.errors.contactRequired',
      path: ['contact_wechat'],
    }
  )

export type AgentApplicationFormValues = z.infer<
  typeof agentApplicationFormSchema
>

export const affWithdrawalFormSchema = z.object({
  payout_channel: z.enum(['alipay', 'wechat']),
  payee_name: z
    .string()
    .trim()
    .min(2, 'wallet.affWithdraw.errors.payeeName')
    .max(32, 'wallet.affWithdraw.errors.payeeName'),
  payee_account: z
    .string()
    .trim()
    .min(3, 'wallet.affWithdraw.errors.payeeAccount')
    .max(128, 'wallet.affWithdraw.errors.payeeAccount'),
  user_note: z.string().trim().max(200),
})

export type AffWithdrawalFormValues = z.infer<typeof affWithdrawalFormSchema>

export const DEFAULT_AGENT_PROGRAM: AgentProgramSummary = {
  enabled: false,
  gateway_fee_ratio: 0.08,
  subdomain_base: 'partner.openbridger.com',
  rebate_ratio: 0.12,
  min_withdrawal_cny: 50,
  silver_tier_threshold_cny: 3000,
  gold_tier_threshold_cny: 15000,
  gold_tier_discount_ratio: 0.75,
  private_flagship_cny: 2980,
  private_maint_yearly_cny: 599,
  plans: [
    {
      code: 'pilot_98',
      price_cny: 98,
      billing_cycle: 'yearly',
      hosted_months: 12,
      discount_ratio: 0.85,
      rebate_target_cny: 1000,
      allow_custom_domain: false,
      white_label: false,
      self_server: false,
      group_name: 'agent_campus',
    },
    {
      code: 'pro_198',
      price_cny: 198,
      billing_cycle: 'yearly',
      hosted_months: 12,
      discount_ratio: 0.8,
      rebate_target_cny: 2000,
      allow_custom_domain: true,
      white_label: true,
      self_server: false,
      group_name: 'agent_pro',
    },
    {
      code: 'private_1280',
      price_cny: 980,
      original_price_cny: 1280,
      billing_cycle: 'one_time',
      hosted_months: 1,
      discount_ratio: 0.75,
      allow_custom_domain: true,
      white_label: true,
      self_server: true,
      group_name: 'agent_private',
    },
  ],
}

export function resolveAgentProgramSummary(
  statusData: Record<string, unknown> | null | undefined
): AgentProgramSummary {
  const raw = statusData?.agent_program as
    | Partial<AgentProgramSummary>
    | undefined
  if (!raw || !Array.isArray(raw.plans) || raw.plans.length === 0) {
    return DEFAULT_AGENT_PROGRAM
  }
  return {
    enabled: raw.enabled === true,
    gateway_fee_ratio: raw.gateway_fee_ratio ?? DEFAULT_AGENT_PROGRAM.gateway_fee_ratio,
    subdomain_base: raw.subdomain_base || DEFAULT_AGENT_PROGRAM.subdomain_base,
    rebate_ratio: raw.rebate_ratio ?? DEFAULT_AGENT_PROGRAM.rebate_ratio,
    min_withdrawal_cny:
      raw.min_withdrawal_cny || DEFAULT_AGENT_PROGRAM.min_withdrawal_cny,
    silver_tier_threshold_cny:
      raw.silver_tier_threshold_cny ||
      DEFAULT_AGENT_PROGRAM.silver_tier_threshold_cny,
    gold_tier_threshold_cny:
      raw.gold_tier_threshold_cny ||
      DEFAULT_AGENT_PROGRAM.gold_tier_threshold_cny,
    gold_tier_discount_ratio:
      raw.gold_tier_discount_ratio ||
      DEFAULT_AGENT_PROGRAM.gold_tier_discount_ratio,
    private_flagship_cny:
      raw.private_flagship_cny || DEFAULT_AGENT_PROGRAM.private_flagship_cny,
    private_maint_yearly_cny:
      raw.private_maint_yearly_cny ||
      DEFAULT_AGENT_PROGRAM.private_maint_yearly_cny,
    payment_instruction: raw.payment_instruction,
    plans: raw.plans,
  }
}
