import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { useDebounce } from '@/hooks/use-debounce'

import { checkAgentSubdomain, submitAgentApplication } from '../api'
import {
  agentApplicationFormSchema,
  type AgentApplicationFormValues,
} from '../lib/schema'
import type {
  AgentApplication,
  AgentPlanCode,
  AgentProgramSummary,
} from '../types'

export interface ApplicationDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  program: AgentProgramSummary
  existing: AgentApplication | null
  defaultPlanCode: AgentPlanCode
}

export function ApplicationDialog(props: ApplicationDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const form = useForm<AgentApplicationFormValues>({
    resolver: zodResolver(agentApplicationFormSchema),
    defaultValues: {
      plan_code: props.defaultPlanCode,
      site_name: '',
      subdomain_slug: '',
      logo_url: '',
      contact_wechat: '',
      contact_email: '',
      promotion_channel: '',
      agreed_terms: false,
    },
  })

  useEffect(() => {
    if (!props.open) return
    if (props.existing) {
      form.reset({
        plan_code: props.existing.plan_code,
        site_name: props.existing.site_name,
        subdomain_slug: props.existing.subdomain_slug,
        logo_url: props.existing.logo_url || '',
        contact_wechat: props.existing.contact_wechat || '',
        contact_email: props.existing.contact_email || '',
        promotion_channel: props.existing.promotion_channel || '',
        agreed_terms: props.existing.agreed_terms,
      })
      return
    }
    form.setValue('plan_code', props.defaultPlanCode)
  }, [props.existing, props.open, props.defaultPlanCode, form])

  const rawSlug = form.watch('subdomain_slug')
  const debouncedSlug = useDebounce(rawSlug.trim().toLowerCase(), 350)

  const slugCheckQuery = useQuery({
    queryKey: ['agent-subdomain-check', debouncedSlug],
    queryFn: () => checkAgentSubdomain(debouncedSlug),
    enabled: props.open && debouncedSlug.length >= 3,
    staleTime: 10_000,
  })

  const mutation = useMutation({
    mutationFn: submitAgentApplication,
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('agentJoin.form.submitSuccess'))
        void queryClient.invalidateQueries({
          queryKey: ['agent-application-self'],
        })
        props.onOpenChange(false)
        return
      }
      toast.error(res.message || t('agentJoin.form.submitFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('agentJoin.form.submitFailed')
      toast.error(msg)
    },
  })

  const onSubmit = (values: AgentApplicationFormValues) => {
    if (slugCheckQuery.data?.data && !slugCheckQuery.data.data.available) {
      form.setError('subdomain_slug', {
        message:
          slugCheckQuery.data.data.reason ||
          t('agentJoin.form.errors.subdomainTaken'),
      })
      return
    }
    mutation.mutate(values)
  }

  const slugFeedback = slugCheckQuery.data?.data

  const getPlanLabel = (code: AgentPlanCode): string => {
    if (code === 'pilot_98') return t('agentJoin.plans.pilotTitle')
    if (code === 'pro_198') return t('agentJoin.plans.proTitle')
    return t('agentJoin.plans.privateTitle')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('agentJoin.form.dialogTitle')}
      description={t('agentJoin.form.dialogDesc')}
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='agent-application-form'
            disabled={mutation.isPending}
          >
            {mutation.isPending ? (
              <Loader2 className='mr-2 size-4 animate-spin' />
            ) : null}
            {t('agentJoin.form.submitBtn')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id='agent-application-form'
          onSubmit={form.handleSubmit(onSubmit)}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='plan_code'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('agentJoin.form.planLabel')}</FormLabel>
                <div className='grid grid-cols-1 gap-2.5 sm:grid-cols-3'>
                  {props.program.plans.map((plan) => {
                    const selected = field.value === plan.code
                    return (
                      <button
                        key={plan.code}
                        type='button'
                        aria-pressed={selected}
                        onClick={() => field.onChange(plan.code)}
                        className={`rounded-xl border p-3 text-left transition ${
                          selected
                            ? 'border-primary bg-primary/8'
                            : 'border-border hover:bg-muted/50'
                        }`}
                      >
                        <div className='text-xs font-semibold'>
                          {getPlanLabel(plan.code)}
                        </div>
                        <div className='mt-1 text-base font-bold tabular-nums'>
                          ¥{plan.price_cny}
                          <span className='text-muted-foreground ml-1 text-xs font-normal'>
                            {plan.self_server
                              ? ''
                              : `/ ${t('agentJoin.plans.perYear')}`}
                          </span>
                        </div>
                        <div className='text-muted-foreground mt-0.5 text-xs'>
                          {(plan.discount_ratio * 10).toFixed(1)}{' '}
                          {t('agentJoin.plans.discountUnit')}
                        </div>
                      </button>
                    )
                  })}
                </div>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
            <FormField
              control={form.control}
              name='site_name'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('agentJoin.form.siteNameLabel')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('agentJoin.form.siteNamePlaceholder')}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='subdomain_slug'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('agentJoin.form.subdomainLabel')}</FormLabel>
                  <FormControl>
                    <div className='flex items-center gap-1.5'>
                      <Input
                        placeholder='sparklab'
                        className='font-mono'
                        {...field}
                      />
                      <span className='text-muted-foreground shrink-0 font-mono text-xs'>
                        .{props.program.subdomain_base}
                      </span>
                    </div>
                  </FormControl>
                  {slugFeedback ? (
                    <p
                      className={`text-xs ${
                        slugFeedback.available
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-destructive'
                      }`}
                    >
                      {slugFeedback.available
                        ? t('agentJoin.form.subdomainAvailable', {
                            domain: slugFeedback.full_domain,
                          })
                        : slugFeedback.reason}
                    </p>
                  ) : null}
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <FormField
            control={form.control}
            name='logo_url'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('agentJoin.form.logoLabel')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder='https://example.com/logo.png'
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
            <FormField
              control={form.control}
              name='contact_wechat'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('agentJoin.form.wechatLabel')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('agentJoin.form.wechatPlaceholder')}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='contact_email'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('agentJoin.form.emailLabel')}</FormLabel>
                  <FormControl>
                    <Input placeholder='you@university.edu.cn' {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <FormField
            control={form.control}
            name='promotion_channel'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('agentJoin.form.channelLabel')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={3}
                    placeholder={t('agentJoin.form.channelPlaceholder')}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='agreed_terms'
            render={({ field }) => (
              <FormItem className='bg-muted/35 flex flex-row items-start gap-3 rounded-xl p-3.5'>
                <FormControl>
                  <Checkbox
                    checked={field.value}
                    onCheckedChange={(checked) =>
                      field.onChange(Boolean(checked))
                    }
                  />
                </FormControl>
                <div className='space-y-1 text-xs leading-relaxed'>
                  <FormLabel className='text-xs font-medium leading-relaxed'>
                    {t('agentJoin.form.termsCheckbox')}
                  </FormLabel>
                  <FormMessage />
                </div>
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
