import { Calculator, Sparkles } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Slider } from '@/components/ui/slider'

import type { AgentProgramSummary } from '../types'

export interface ProfitCalculatorProps {
  program: AgentProgramSummary
}

interface PresetScenario {
  id: string
  labelKey: string
  users: number
  spendCNY: number
  markupPct: number
}

const SCENARIO_PRESETS: readonly PresetScenario[] = [
  {
    id: 'dorm',
    labelKey: 'agentJoin.calc.presetDorm',
    users: 15,
    spendCNY: 50,
    markupPct: 20,
  },
  {
    id: 'xhs',
    labelKey: 'agentJoin.calc.presetXhs',
    users: 45,
    spendCNY: 60,
    markupPct: 25,
  },
  {
    id: 'studio',
    labelKey: 'agentJoin.calc.presetStudio',
    users: 120,
    spendCNY: 80,
    markupPct: 30,
  },
]

export function ProfitCalculator(props: ProfitCalculatorProps) {
  const { t } = useTranslation()
  const [activeUsers, setActiveUsers] = useState(30)
  const [monthlySpend, setMonthlySpend] = useState(60)
  const [markupPct, setMarkupPct] = useState(25)

  const baseVolumeCNY = activeUsers * monthlySpend
  const markupRatio = 1 + markupPct / 100
  const grossSubsiteRevenue = baseVolumeCNY * markupRatio

  const referralMonthly = Math.round(baseVolumeCNY * props.program.rebate_ratio)
  const campusDiscount =
    props.program.plans.find((p) => p.code === 'pilot_98')?.discount_ratio ??
    0.85
  const proDiscount =
    props.program.plans.find((p) => p.code === 'pro_198')?.discount_ratio ?? 0.8
  const proPrice =
    props.program.plans.find((p) => p.code === 'pro_198')?.price_cny ?? 198

  const feeRatio = props.program.gateway_fee_ratio ?? 0.08
  const campusMonthlyProfit = Math.max(
    0,
    Math.round(grossSubsiteRevenue * (1 - feeRatio) - baseVolumeCNY * campusDiscount)
  )
  const proMonthlyProfit = Math.max(
    0,
    Math.round(grossSubsiteRevenue * (1 - feeRatio) - baseVolumeCNY * proDiscount)
  )
  const proYearlyProfit = proMonthlyProfit * 12
  const paybackDays =
    proMonthlyProfit > 0
      ? Math.max(1, Math.ceil((proPrice / proMonthlyProfit) * 30))
      : 30

  return (
    <section className='relative mx-auto max-w-6xl px-4 py-8 sm:px-6 sm:py-12 lg:px-8'>
      <Card className='ob-card border-primary/25 rounded-[2rem] py-0 shadow-none'>
        <CardContent className='grid grid-cols-1 gap-8 p-6 sm:p-10 lg:grid-cols-[1.1fr_1fr] lg:items-center'>
          <div className='space-y-6'>
            <div>
              <span className='ob-chip-primary inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-semibold'>
                <Calculator className='size-3.5' aria-hidden='true' />
                {t('agentJoin.calc.badge')}
              </span>
              <h3 className='ob-serif-heading text-foreground mt-3 text-2xl font-bold tracking-tight sm:text-3xl'>
                {t('agentJoin.calc.title')}
              </h3>
              <p className='text-muted-foreground mt-1.5 text-sm'>
                {t('agentJoin.calc.subtitle')}
              </p>
            </div>

            <div className='flex flex-wrap gap-2'>
              {SCENARIO_PRESETS.map((preset) => (
                <button
                  key={preset.id}
                  type='button'
                  onClick={() => {
                    setActiveUsers(preset.users)
                    setMonthlySpend(preset.spendCNY)
                    setMarkupPct(preset.markupPct)
                  }}
                  className='border-border hover:border-primary/50 bg-background/80 rounded-full border px-3.5 py-1.5 text-xs font-medium transition'
                >
                  {t(preset.labelKey)}
                </button>
              ))}
            </div>

            <div className='space-y-5'>
              <div className='space-y-2'>
                <div className='flex justify-between text-sm'>
                  <span className='text-muted-foreground'>
                    {t('agentJoin.calc.sliderUsers')}
                  </span>
                  <strong className='tabular-nums'>
                    {activeUsers} {t('agentJoin.calc.unitPeople')}
                  </strong>
                </div>
                <Slider
                  value={[activeUsers]}
                  min={5}
                  max={200}
                  step={5}
                  onValueChange={(val) => {
                    const next = Array.isArray(val) ? val[0] : val
                    if (typeof next === 'number') setActiveUsers(next)
                  }}
                />
              </div>

              <div className='space-y-2'>
                <div className='flex justify-between text-sm'>
                  <span className='text-muted-foreground'>
                    {t('agentJoin.calc.sliderSpend')}
                  </span>
                  <strong className='tabular-nums'>¥{monthlySpend} / mo</strong>
                </div>
                <Slider
                  value={[monthlySpend]}
                  min={20}
                  max={200}
                  step={10}
                  onValueChange={(val) => {
                    const next = Array.isArray(val) ? val[0] : val
                    if (typeof next === 'number') setMonthlySpend(next)
                  }}
                />
              </div>

              <div className='space-y-2'>
                <div className='flex justify-between text-sm'>
                  <span className='text-muted-foreground'>
                    {t('agentJoin.calc.sliderMarkup')}
                  </span>
                  <strong className='text-primary tabular-nums'>
                    +{markupPct}% ({markupRatio.toFixed(2)}x)
                  </strong>
                </div>
                <Slider
                  value={[markupPct]}
                  min={0}
                  max={60}
                  step={5}
                  onValueChange={(val) => {
                    const next = Array.isArray(val) ? val[0] : val
                    if (typeof next === 'number') setMarkupPct(next)
                  }}
                />
              </div>
            </div>
          </div>

          <div className='bg-muted/35 border-border space-y-4 rounded-3xl border p-6'>
            <div className='flex items-center justify-between'>
              <span className='text-muted-foreground text-xs font-semibold uppercase'>
                {t('agentJoin.calc.resultHeader')}
              </span>
              <Badge className='rounded-full'>
                <Sparkles className='mr-1 size-3' aria-hidden='true' />
                {t('agentJoin.calc.paybackDays', { days: paybackDays })}
              </Badge>
            </div>

            <div className='border-primary/30 bg-primary/8 rounded-2xl border p-4'>
              <div className='text-muted-foreground text-xs font-medium'>
                {t('agentJoin.calc.proSiteMonthlyLabel')}
              </div>
              <div className='text-foreground mt-1 text-3xl font-extrabold tabular-nums'>
                ¥{proMonthlyProfit.toLocaleString()}
                <span className='text-muted-foreground ml-1.5 text-sm font-normal'>
                  / {t('agentJoin.calc.month')}
                </span>
              </div>
              <div className='text-primary mt-1 text-xs font-semibold tabular-nums'>
                {t('agentJoin.calc.yearlyProjection', {
                  yearly: proYearlyProfit.toLocaleString(),
                })}
              </div>
            </div>

            <div className='grid grid-cols-2 gap-3 text-sm'>
              <div className='bg-background/80 rounded-xl p-3.5'>
                <div className='text-muted-foreground text-xs'>
                  {t('agentJoin.calc.campusMonthlyLabel')}
                </div>
                <div className='mt-1 text-lg font-bold tabular-nums'>
                  ¥{campusMonthlyProfit.toLocaleString()} /{' '}
                  {t('agentJoin.calc.month')}
                </div>
              </div>
              <div className='bg-background/80 rounded-xl p-3.5'>
                <div className='text-muted-foreground text-xs'>
                  {t('agentJoin.calc.referralMonthlyLabel')}
                </div>
                <div className='mt-1 text-lg font-bold tabular-nums'>
                  ¥{referralMonthly.toLocaleString()} /{' '}
                  {t('agentJoin.calc.month')}
                </div>
              </div>
            </div>

            <p className='text-muted-foreground text-xs leading-relaxed'>
              {t('agentJoin.calc.milestoneHint', {
                fee: Math.round(feeRatio * 100),
                gross: Math.round(grossSubsiteRevenue).toLocaleString(),
              })}
            </p>
          </div>
        </CardContent>
      </Card>
    </section>
  )
}
