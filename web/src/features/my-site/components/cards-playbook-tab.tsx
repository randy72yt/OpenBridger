import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Gift, Loader2, RotateCcw, Sparkles } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  mintSelfAgentSiteCards,
  refundSelfAgentSiteCard,
} from '@/features/agent-join/api'
import type {
  AgentSiteCardItem,
  AgentSiteInfo,
} from '@/features/agent-join/types'
import { formatQuota } from '@/lib/format'

export interface CardsPlaybookTabProps {
  site: AgentSiteInfo
  fullSubdomain: string
  ownerWalletCNY: number
  cards: AgentSiteCardItem[]
}

export function CardsPlaybookTab(props: CardsPlaybookTabProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [batchName, setBatchName] = useState('校园月卡')
  const [faceCNY, setFaceCNY] = useState(20)
  const [count, setCount] = useState(5)
  const [trialOnce, setTrialOnce] = useState(false)
  const [mintedKeys, setMintedKeys] = useState<string[]>([])

  const totalFaceCNY = faceCNY * count
  const estWholesaleCostCNY = +(
    totalFaceCNY * props.site.wholesale_ratio
  ).toFixed(2)

  const mintMutation = useMutation({
    mutationFn: () =>
      mintSelfAgentSiteCards({
        name: batchName.trim(),
        face_cny: faceCNY,
        count,
        trial_once: trialOnce,
        expire_days: 365,
      }),
    onSuccess: (res) => {
      if (res.success && res.data) {
        setMintedKeys(res.data.keys)
        toast.success(t('mySite.cards.mintSuccess', { count }))
        void queryClient.invalidateQueries({ queryKey: ['my-agent-site'] })
        return
      }
      toast.error(res.message || t('mySite.cards.mintFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('mySite.cards.mintFailed')
      toast.error(msg)
    },
  })

  const refundMutation = useMutation({
    mutationFn: (cardId: number) => refundSelfAgentSiteCard(cardId),
    onSuccess: (res) => {
      if (res.success && res.data) {
        toast.success(
          t('mySite.cards.refundSuccess', {
            cny: res.data.refunded_cny.toFixed(2),
          })
        )
        void queryClient.invalidateQueries({ queryKey: ['my-agent-site'] })
        return
      }
      toast.error(res.message || t('mySite.cards.refundFailed'))
    },
    onError: (err: unknown) => {
      const msg =
        (err as { response?: { data?: { message?: string } } })?.response?.data
          ?.message || t('mySite.cards.refundFailed')
      toast.error(msg)
    },
  })

  const siteHttpsUrl = props.site.custom_domain
    ? `https://${props.site.custom_domain}`
    : `https://${props.fullSubdomain}`

  const playbookTemplates = [
    {
      title: t('mySite.playbook.xhsTitle'),
      content: `【科研/代码党自用分享】不用折腾网络，一个入口同时调用 Claude Sonnet 4.6 + GPT-5 + DeepSeek！支持 Zotero 论文翻译、Cursor、Claude Code 直接填 Key 即用。评论区或私信免费领新人体验卡 👉 ${siteHttpsUrl}`,
    },
    {
      title: t('mySite.playbook.xianyuTitle'),
      content: `【自动发货·秒到账】${props.site.site_name} · 大模型算力充值卡密，按量计费永不过期，完美兼容 Cherry Studio / Cursor / Zotero 沉浸式翻译。拍下自动发卡密，登录 ${siteHttpsUrl} 在「钱包-兑换码」输入即充！`,
    },
  ]

  return (
    <div className='space-y-4'>
      <Card className='rounded-2xl py-0'>
        <CardContent className='space-y-4 p-5 sm:p-6'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div>
              <h3 className='text-base font-semibold'>
                {t('mySite.cards.mintTitle')}
              </h3>
              <p className='text-muted-foreground text-xs'>
                {t('mySite.cards.mintDesc')}
              </p>
            </div>
            <div className='text-xs'>
              {t('mySite.cards.wholesaleWallet')}:{' '}
              <strong className='tabular-nums'>
                ¥{props.ownerWalletCNY.toFixed(2)}
              </strong>
            </div>
          </div>

          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => {
                setBatchName('新人限领体验卡')
                setFaceCNY(2)
                setCount(10)
                setTrialOnce(true)
              }}
            >
              <Gift className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('mySite.cards.presetTrialHook')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => {
                setBatchName('¥29.9 科研周卡')
                setFaceCNY(25)
                setCount(5)
                setTrialOnce(false)
              }}
            >
              <Sparkles className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('mySite.cards.presetWeekly')}
            </Button>
          </div>

          <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
            <div className='space-y-1.5'>
              <Label>{t('mySite.cards.batchNameLabel')}</Label>
              <Input
                value={batchName}
                onChange={(e) => setBatchName(e.target.value)}
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('mySite.cards.faceCnyLabel')}</Label>
              <Input
                type='number'
                min={0.5}
                step={0.5}
                value={faceCNY}
                onChange={(e) => setFaceCNY(Number(e.target.value) || 0)}
              />
            </div>
            <div className='space-y-1.5'>
              <Label>{t('mySite.cards.countLabel')}</Label>
              <Input
                type='number'
                min={1}
                max={50}
                value={count}
                onChange={(e) => setCount(Number(e.target.value) || 1)}
              />
            </div>
          </div>

          <div className='flex items-center gap-2'>
            <Checkbox
              id='trial-once-check'
              checked={trialOnce}
              onCheckedChange={(v) => setTrialOnce(Boolean(v))}
            />
            <Label htmlFor='trial-once-check' className='text-xs'>
              {t('mySite.cards.trialOnceLabel')}
            </Label>
          </div>

          <div className='bg-muted/40 flex flex-wrap items-center justify-between gap-3 rounded-xl p-3.5 text-xs'>
            <div>
              {t('mySite.cards.costPreview', {
                faceTotal: totalFaceCNY.toFixed(2),
                discount: (props.site.wholesale_ratio * 10).toFixed(1),
                cost: estWholesaleCostCNY.toFixed(2),
              })}
            </div>
            <Button
              size='sm'
              disabled={mintMutation.isPending}
              onClick={() => mintMutation.mutate()}
            >
              {mintMutation.isPending ? (
                <Loader2 className='mr-1.5 size-3.5 animate-spin' />
              ) : null}
              {t('mySite.cards.mintBtn')}
            </Button>
          </div>

          {mintedKeys.length > 0 ? (
            <div className='border-primary/30 bg-primary/5 space-y-2 rounded-xl border p-3.5'>
              <div className='flex items-center justify-between text-xs font-semibold'>
                <span>{t('mySite.cards.newlyMintedTitle')}</span>
                <CopyButton value={mintedKeys.join('\n')} />
              </div>
              <pre className='max-h-36 overflow-y-auto font-mono text-xs'>
                {mintedKeys.join('\n')}
              </pre>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <Card className='rounded-2xl py-0'>
        <CardContent className='space-y-3 p-5 sm:p-6'>
          <h3 className='text-base font-semibold'>
            {t('mySite.playbook.sectionTitle')}
          </h3>
          <div className='grid grid-cols-1 gap-3 md:grid-cols-2'>
            {playbookTemplates.map((tpl) => (
              <div
                key={tpl.title}
                className='border-border bg-muted/25 space-y-2 rounded-xl border p-3.5 text-xs'
              >
                <div className='flex items-center justify-between font-semibold'>
                  <span>{tpl.title}</span>
                  <CopyButton value={tpl.content} />
                </div>
                <p className='text-muted-foreground leading-relaxed'>
                  {tpl.content}
                </p>
              </div>
            ))}
          </div>
        </CardContent>
      </Card>

      <Card className='rounded-2xl py-0'>
        <CardContent className='space-y-3 p-5 sm:p-6'>
          <h3 className='text-base font-semibold'>
            {t('mySite.cards.listTitle')} ({props.cards.length})
          </h3>
          {props.cards.length === 0 ? (
            <p className='text-muted-foreground text-xs'>
              {t('mySite.cards.emptyList')}
            </p>
          ) : (
            <div className='space-y-2'>
              {props.cards.map((c) => {
                let statusVariant: 'success' | 'neutral' | 'danger' = 'success'
                let statusLabel = t('mySite.cards.unused')
                if (c.status === 3) {
                  statusVariant = 'neutral'
                  statusLabel = t('mySite.cards.used')
                } else if (c.status !== 1) {
                  statusVariant = 'danger'
                  statusLabel = t('mySite.cards.refunded')
                }
                return (
                  <div
                    key={c.id}
                    className='border-border flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-xs'
                  >
                    <div className='space-y-0.5'>
                      <div className='flex items-center gap-2 font-medium'>
                        <span>{c.name}</span>
                        <span>({formatQuota(c.quota)})</span>
                        {c.trial_once === 1 ? (
                          <StatusBadge variant='info'>
                            {t('mySite.cards.trialTag')}
                          </StatusBadge>
                        ) : null}
                        <StatusBadge variant={statusVariant}>
                          {statusLabel}
                        </StatusBadge>
                      </div>
                      <code className='text-muted-foreground font-mono'>
                        {c.key}
                      </code>
                    </div>
                    <div className='flex items-center gap-2'>
                      <CopyButton value={c.key} />
                      {c.status === 1 ? (
                        <Button
                          size='sm'
                          variant='outline'
                          className='h-8 text-xs'
                          disabled={refundMutation.isPending}
                          onClick={() => refundMutation.mutate(c.id)}
                        >
                          <RotateCcw
                            className='mr-1 size-3'
                            aria-hidden='true'
                          />
                          {t('mySite.cards.refundBtn')}
                        </Button>
                      ) : null}
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
