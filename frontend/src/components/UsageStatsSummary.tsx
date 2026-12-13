import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { BarChart3, Clock, Gauge, Zap } from 'lucide-react'
import type { UsageStats } from '../types'
import { formatUsageNumber, inputCacheHitRate, rangeInputCacheHitRate } from '../lib/usageFormat'
import { Card, CardContent } from '@/components/ui/card'

interface UsageStatsSummaryProps {
  stats: UsageStats
  className?: string
  rangeLabel?: string
  showFullUsageNumbers?: boolean
}

export default function UsageStatsSummary({
  stats,
  className = '',
  rangeLabel,
  showFullUsageNumbers = false,
}: UsageStatsSummaryProps) {
  const { t, i18n } = useTranslation()
  const locale = i18n.language
  const rangeParams = rangeLabel ? { range: rangeLabel } : undefined
  const totalCacheRate = inputCacheHitRate(stats.total_cached_tokens, stats.total_input_tokens ?? stats.total_prompt_tokens)

  return (
    <Card className={`py-0 border-border/70 bg-card shadow-2xs ${className}`}>
      <CardContent className="p-4.5 sm:p-5.5">
        <h3 className="mb-3.5 text-sm font-bold text-foreground tracking-tight">{t('dashboard.usageStats')}</h3>
        <div className="grid gap-3.5 md:grid-cols-2 xl:grid-cols-4">
          <MetricGroup
            icon={<BarChart3 className="size-4.5" />}
            iconBg="bg-blue-500/10 text-blue-600 dark:text-blue-400 ring-1 ring-blue-500/20"
            title={t('dashboard.trafficGroup')}
            primaryLabel={rangeLabel ? t('dashboard.rangeRequests', rangeParams) : t('dashboard.todayRequests')}
            primaryValue={formatInteger(stats.today_requests, locale)}
          >
            <MetricLine label={t('dashboard.totalRequests')} value={formatInteger(stats.total_requests, locale)} />
            <MetricLine
              label={t('dashboard.rpmTpm')}
              value={`${formatInteger(stats.rpm, locale)} / ${formatUsageNumber(stats.tpm, showFullUsageNumbers, locale)}`}
            />
          </MetricGroup>

          <MetricGroup
            icon={<Zap className="size-4.5" />}
            iconBg="bg-purple-500/10 text-purple-600 dark:text-purple-400 ring-1 ring-purple-500/20"
            title={t('dashboard.tokenGroup')}
            primaryLabel={rangeLabel ? t('dashboard.rangeTokens', rangeParams) : t('dashboard.todayTokens')}
            primaryValue={formatUsageNumber(stats.today_tokens, showFullUsageNumbers, locale)}
          >
            <MetricLine label={t('dashboard.totalTokens')} value={formatUsageNumber(stats.total_tokens, showFullUsageNumbers, locale)} />
            <MetricLine
              label={t('dashboard.billing')}
              value={`${rangeLabel ? t('dashboard.rangeCost', rangeParams) : t('usage.todayCost')}: ${formatMoney(stats.today_user_billed)} / ${t('dashboard.totalCostShort')}: ${formatMoney(stats.total_user_billed)}`}
            />
          </MetricGroup>

          <MetricGroup
            icon={<Gauge className="size-4.5" />}
            iconBg="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 ring-1 ring-emerald-500/20"
            title={t('dashboard.cacheGroup')}
            primaryLabel={rangeLabel ? t('dashboard.rangeCacheHitRate', rangeParams) : t('dashboard.todayCacheHitRate')}
            primaryValue={`${rangeInputCacheHitRate(stats).toFixed(1)}%`}
          >
            <MetricLine
              label={rangeLabel ? t('dashboard.rangeCachedTokens', rangeParams) : t('dashboard.todayCachedTokens')}
              value={formatUsageNumber(stats.today_cached_tokens ?? 0, showFullUsageNumbers, locale)}
            />
            <MetricLine label={t('dashboard.totalCacheHitRate')} value={`${totalCacheRate.toFixed(1)}%`} />
          </MetricGroup>

          <MetricGroup
            icon={<Clock className="size-4.5" />}
            iconBg="bg-cyan-500/10 text-cyan-600 dark:text-cyan-400 ring-1 ring-cyan-500/20"
            title={t('dashboard.healthGroup')}
            primaryLabel={t('dashboard.avgFirstTokenLatency')}
            primaryValue={formatLatency(stats.avg_first_token_ms)}
          >
            <MetricLine label={t('dashboard.avgCompletionLatency')} value={formatLatency(stats.avg_duration_ms)} />
            <MetricLine
              label={rangeLabel ? t('dashboard.rangeErrorRate', rangeParams) : t('dashboard.todayErrorRate')}
              value={formatPercent(stats.error_rate)}
              tone={stats.error_rate > 1 ? 'danger' : 'default'}
            />
          </MetricGroup>
        </div>
      </CardContent>
    </Card>
  )
}

function MetricGroup({
  icon,
  iconBg,
  title,
  primaryLabel,
  primaryValue,
  children,
}: {
  icon: ReactNode
  iconBg: string
  title: string
  primaryLabel: string
  primaryValue: string
  children: ReactNode
}) {
  return (
    <section className="min-w-0 rounded-xl border border-border/70 bg-card p-4 shadow-2xs transition-all duration-200 hover:border-border">
      <div className="mb-3 flex items-center gap-3">
        <div className={`flex size-8.5 shrink-0 items-center justify-center rounded-xl ${iconBg}`} aria-hidden="true">
          {icon}
        </div>
        <div className="min-w-0">
          <div className="truncate text-xs font-bold uppercase tracking-wider text-foreground/90" title={title}>{title}</div>
          <div className="truncate text-[11px] text-muted-foreground" title={primaryLabel}>{primaryLabel}</div>
        </div>
      </div>
      <div className="truncate text-[26px] font-extrabold leading-none tabular-nums tracking-tight text-foreground sm:text-[28px]" title={primaryValue}>
        {primaryValue}
      </div>
      <div className="mt-3 space-y-1.5 border-t border-border/60 pt-2.5">
        {children}
      </div>
    </section>
  )
}

function MetricLine({ label, value, tone = 'default' }: { label: string; value: string; tone?: 'default' | 'danger' }) {
  return (
    <div className="flex min-w-0 items-center justify-between gap-3 text-xs">
      <span className="truncate text-muted-foreground" title={label}>{label}</span>
      <span className={`shrink-0 font-semibold font-mono tabular-nums ${tone === 'danger' ? 'text-destructive font-bold' : 'text-foreground'}`} title={value}>
        {value}
      </span>
    </div>
  )
}

function formatInteger(value: number, locale: string): string {
  return Math.round(value).toLocaleString(locale)
}

function formatPercent(value: number): string {
  return `${value.toFixed(value >= 10 ? 1 : 2)}%`
}

function formatLatency(value?: number): string {
  const ms = value ?? 0
  if (ms <= 0) return '-'
  if (ms >= 1000) return `${(ms / 1000).toFixed(1)}s`
  return `${Math.round(ms)}ms`
}

function formatMoney(value: number): string {
  if (value >= 100) return `$${value.toLocaleString(undefined, { maximumFractionDigits: 1 })}`
  if (value >= 1) return `$${value.toFixed(2)}`
  return `$${value.toFixed(4)}`
}
