import { useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Activity, Clock3, Gauge, Loader2, RadioTower, Save } from 'lucide-react'
import type { AccountRow, ChannelMonitorConfig } from '../types'
import { api } from '../api'
import { useToast } from '../hooks/useToast'
import { getErrorMessage } from '../utils/error'
import Modal from './Modal'
import StateShell from './StateShell'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

interface ChannelMonitorConfigDialogProps {
  account: AccountRow | null
  show: boolean
  onClose: () => void
  onSaved?: () => void
}

export default function ChannelMonitorConfigDialog({
  account,
  show,
  onClose,
  onSaved,
}: ChannelMonitorConfigDialogProps) {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const modelListId = useId()
  const [config, setConfig] = useState<ChannelMonitorConfig | null>(null)
  const [enabled, setEnabled] = useState(false)
  const [intervalInput, setIntervalInput] = useState('5')
  const [model, setModel] = useState('')
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    if (!show || !account) return undefined
    const controller = new AbortController()
    setLoading(true)
    setError('')
    setConfig(null)
    void api.getChannelMonitorConfig(account.id, controller.signal)
      .then((next) => {
        setConfig(next)
        setEnabled(next.enabled)
        setIntervalInput(String(next.interval_minutes || 5))
        setModel(next.model || next.available_models[0] || '')
      })
      .catch((cause: unknown) => {
        if (cause instanceof DOMException && cause.name === 'AbortError') return
        setError(getErrorMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [account, reloadKey, show])

  const interval = Number.parseInt(intervalInput, 10)
  const intervalValid = Number.isInteger(interval) && interval >= 1 && interval <= 60
  const modelValid = !enabled || Boolean(model.trim())
  const canSave = Boolean(config) && !loading && !saving && intervalValid && modelValid
  const dailyCalls = useMemo(
    () => intervalValid ? Math.ceil(1440 / interval) : 0,
    [interval, intervalValid],
  )

  const handleSave = async () => {
    if (!account || !canSave) return
    setSaving(true)
    try {
      await api.updateChannelMonitorConfig(account.id, {
        enabled,
        interval_minutes: interval,
        model: model.trim(),
      })
      showToast(enabled ? t('channelMonitor.config.savedEnabled') : t('channelMonitor.config.savedDisabled'))
      onSaved?.()
      onClose()
    } catch (cause) {
      showToast(t('channelMonitor.config.saveFailed', { error: getErrorMessage(cause) }), 'error')
    } finally {
      setSaving(false)
    }
  }

  if (!account) return null

  return (
    <Modal
      show={show}
      title={
        <span className="inline-flex items-center gap-2">
          <RadioTower className="size-5 text-primary" />
          {t('channelMonitor.config.title')}
        </span>
      }
      onClose={() => { if (!saving) onClose() }}
      contentClassName="sm:max-w-[560px]"
      footer={
        <>
          <Button variant="outline" onClick={onClose} disabled={saving}>{t('channelMonitor.config.cancel')}</Button>
          <Button onClick={() => void handleSave()} disabled={!canSave}>
            {saving ? <Loader2 className="size-4 animate-spin" /> : <Save className="size-4" />}
            {t('channelMonitor.config.save')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-sm leading-relaxed text-muted-foreground">
          {t('channelMonitor.config.description')}
        </p>
        <div className="flex items-center justify-between gap-3 rounded-lg border border-border/70 bg-muted/25 p-3.5">
          <div className="min-w-0">
            <p className="truncate text-sm font-semibold text-foreground">
              {account.name || account.email || `ID ${account.id}`}
            </p>
            <p className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground">
              {account.base_url || t('channelMonitor.config.accountIdFallback', { id: account.id })}
            </p>
          </div>
          <Badge variant="outline">Responses API</Badge>
        </div>

        <StateShell
          loading={loading}
          error={error || null}
          onRetry={() => setReloadKey((value) => value + 1)}
          loadingTitle={t('channelMonitor.config.loadingTitle')}
          loadingDescription={t('channelMonitor.config.loadingDescription')}
          errorTitle={t('channelMonitor.config.errorTitle')}
        >
          {config ? (
            <div className="space-y-4">
              <div className="flex items-center justify-between gap-4 rounded-lg border border-border bg-card p-4 shadow-2xs">
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center gap-2 text-sm font-semibold text-foreground">
                    <Activity className="size-4 text-emerald-500" />
                    {t('channelMonitor.config.enableTitle')}
                  </div>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    {t('channelMonitor.config.enableDesc')}
                  </p>
                </div>
                <Switch
                  checked={enabled}
                  onCheckedChange={setEnabled}
                  aria-label={t('channelMonitor.config.enableTitle')}
                />
              </div>

              <div className="grid gap-4 rounded-lg border border-border bg-card p-4 shadow-2xs sm:grid-cols-2">
                <div className="space-y-2">
                  <label htmlFor="channel-monitor-interval" className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                    <Clock3 className="size-3.5 text-amber-500" />
                    {t('channelMonitor.config.intervalLabel')}
                  </label>
                  <div className="relative">
                    <Input
                      id="channel-monitor-interval"
                      type="number"
                      min={1}
                      max={60}
                      step={1}
                      value={intervalInput}
                      onChange={(event) => setIntervalInput(event.target.value)}
                      disabled={!enabled}
                      aria-invalid={!intervalValid}
                      className="pr-14 tabular-nums"
                    />
                    <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs text-muted-foreground">
                      {t('channelMonitor.config.intervalUnit')}
                    </span>
                  </div>
                  <p className="text-[11px] leading-relaxed text-muted-foreground">
                    {enabled && intervalValid
                      ? t('channelMonitor.config.intervalHintWithDaily', { count: dailyCalls })
                      : t('channelMonitor.config.intervalHint')}
                  </p>
                </div>

                <div className="space-y-2">
                  <label htmlFor="channel-monitor-model" className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                    <Gauge className="size-3.5 text-sky-500" />
                    {t('channelMonitor.config.modelLabel')}
                  </label>
                  <Input
                    id="channel-monitor-model"
                    list={modelListId}
                    value={model}
                    onChange={(event) => setModel(event.target.value)}
                    placeholder={t('channelMonitor.config.modelPlaceholder')}
                    disabled={!enabled}
                    aria-invalid={!modelValid}
                    autoComplete="off"
                  />
                  <datalist id={modelListId}>
                    {config.available_models.map((item) => <option key={item} value={item} />)}
                  </datalist>
                  <p className="text-[11px] leading-relaxed text-muted-foreground">
                    {t('channelMonitor.config.modelHint')}
                  </p>
                </div>
              </div>

              <div className="rounded-lg border border-sky-500/20 bg-sky-500/5 px-3 py-2.5 text-xs leading-relaxed text-muted-foreground">
                {t('channelMonitor.config.billingNotePrefix')}{' '}
                <code className="font-mono text-foreground">/v1/sub2api/billing</code>{' '}
                {t('channelMonitor.config.billingNoteSuffix')}
              </div>
            </div>
          ) : null}
        </StateShell>
      </div>
    </Modal>
  )
}
