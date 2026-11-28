import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Eye, RotateCcw, Loader2, ShieldCheck } from 'lucide-react'
import { api } from '../api'
import { ValuePill } from '@/components/ui/beautiful'
import { Switch } from '@/components/ui/switch'
import { getErrorMessage } from '../utils/error'

type Policy = { view_enabled: boolean; reset_enabled: boolean }

export default function KeyUsageAccountPermissions({ keyID = 0 }: { keyID?: number }) {
  const { t } = useTranslation()
  const [policy, setPolicy] = useState<Policy | null>(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)
  const global = keyID === 0

  useEffect(() => {
    let cancelled = false
    setPolicy(null)
    setError('')
    setSaved(false)
    void api.getKeyUsageAccountPermissions(keyID).then(value => { if (!cancelled) setPolicy(value) }).catch(e => { if (!cancelled) setError(getErrorMessage(e)) })
    return () => { cancelled = true }
  }, [keyID])

  const update = async (patch: Partial<Policy>) => {
    if (!policy || saving) return
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      const value = await api.setKeyUsageAccountPermissions(keyID, { ...policy, ...patch })
      setPolicy(value)
      setSaved(true)
    } catch (e) { setError(getErrorMessage(e)) }
    finally { setSaving(false) }
  }

  return (
    <section
      className="ak-studio-card"
      aria-label={t(global ? 'keyUsageAccounts.globalTitle' : 'keyUsageAccounts.keyTitle')}
    >
      <header className="flex items-start justify-between gap-3 border-b border-border/70 px-4 py-3.5">
        <div className="flex min-w-0 items-start gap-2.5">
          <span className="ak-portal-icon" aria-hidden="true">
            <ShieldCheck className="size-4 text-primary" />
          </span>
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-foreground">
              {t(global ? 'keyUsageAccounts.globalTitle' : 'keyUsageAccounts.keyTitle')}
            </h3>
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
              {t(global ? 'keyUsageAccounts.globalDesc' : 'keyUsageAccounts.keyDesc')}
            </p>
          </div>
        </div>
        <div className="shrink-0" role={error ? 'alert' : 'status'}>
          {saving ? (
            <ValuePill tone="primary">
              <span className="inline-flex items-center gap-1">
                <Loader2 className="size-3 animate-spin" />
                {t('common.saving')}
              </span>
            </ValuePill>
          ) : error ? (
            <ValuePill tone="danger">{error}</ValuePill>
          ) : saved ? (
            <ValuePill tone="success" dot>
              {t('keyUsageAccounts.saved')}
            </ValuePill>
          ) : (
            <ValuePill tone="neutral">{t('keyUsageAccounts.immediateSave')}</ValuePill>
          )}
        </div>
      </header>
      <div className="divide-y divide-border/60 px-4">
        {([
          ['view_enabled', Eye, global ? 'keyUsageAccounts.view' : 'keyUsageAccounts.inheritView', 'keyUsageAccounts.viewHint'],
          ['reset_enabled', RotateCcw, global ? 'keyUsageAccounts.reset' : 'keyUsageAccounts.inheritReset', 'keyUsageAccounts.resetHint'],
        ] as const).map(([field, Icon, label, hint]) => (
          <div key={field} className="flex items-center justify-between gap-4 py-3.5">
            <div className="min-w-0">
              <label
                htmlFor={`key-usage-${keyID}-${field}`}
                className="inline-flex items-center gap-2 text-[13px] font-medium text-foreground"
              >
                <Icon className="size-3.5 text-muted-foreground" />
                {t(label)}
              </label>
              <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{t(hint)}</p>
            </div>
            <Switch
              id={`key-usage-${keyID}-${field}`}
              checked={policy?.[field] ?? false}
              onCheckedChange={value => void update({ [field]: value })}
              disabled={!policy || saving}
            />
          </div>
        ))}
      </div>
    </section>
  )
}
