import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

type Rules = Record<string, string[]>
type Row = { key: string; plan: string; models: string }

const suggestedPlans = ['free', 'plus', 'team', 'pro', 'prolite', 'promax', 'enterprise', 'edu', 'k12', 'go']
const validID = (id: string) => /^[\p{L}\p{N}._:/@+-]+$/u.test(id) && [...id].length <= 255

export default function CodexPlanModelAllowlists({ value, disabled, onSave }: {
  value: Rules
  disabled: boolean
  onSave: (rules: Rules) => Promise<boolean>
}) {
  const { t } = useTranslation()
  const planListId = useId()
  const nextID = useRef(0)
  const [draft, setDraft] = useState<Row[] | null>(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const rows = draft ?? Object.entries(value).map(([plan, models]) => ({
    key: 'saved-' + plan, plan, models: models.join('\n'),
  }))
  const update = (next: Row[]) => {
    setDraft(next)
    setError('')
  }
  const edit = (key: string, patch: Partial<Pick<Row, 'plan' | 'models'>>) =>
    update(rows.map(row => row.key === key ? { ...row, ...patch } : row))

  const save = async () => {
    const rules = new Map<string, string[]>()
    for (const row of rows) {
      const plan = row.plan.trim().toLowerCase()
      if (!validID(plan)) {
        setError(t('settings.planModelRules.invalidPlan'))
        return
      }
      if (rules.has(plan)) {
        setError(t('settings.planModelRules.duplicate', { plan }))
        return
      }
      const models = row.models.split(/[,\n]/).map(id => id.trim()).filter(Boolean)
      if (!models.length) {
        setError(t('settings.planModelRules.missingModels', { plan }))
        return
      }
      const invalid = models.find(id => !validID(id))
      if (invalid) {
        setError(t('settings.planModelRules.invalidModel', { model: invalid, plan }))
        return
      }
      if (new Set(models.map(id => id.toLowerCase())).size > 200) {
        setError(t('settings.planModelRules.tooMany', { plan }))
        return
      }
      rules.set(plan, models)
    }
    setSaving(true)
    try {
      if (await onSave(Object.fromEntries(rules))) setDraft(null)
    } finally {
      setSaving(false)
    }
  }

  return (
    <fieldset disabled={disabled || saving} className="min-w-0 space-y-3">
      <legend className="sr-only">{t('settings.planModelRules.title')}</legend>
      <datalist id={planListId}>
        {suggestedPlans.map(plan => <option key={plan} value={plan} />)}
      </datalist>
      {rows.length === 0 ? <p className="text-sm text-muted-foreground">{t('settings.planModelRules.empty')}</p> : null}
      {rows.map(row => (
        <div key={row.key} className="grid items-start gap-3 rounded-lg border border-border/60 p-3 sm:grid-cols-[minmax(6rem,1fr)_minmax(0,2fr)_auto]">
          <label className="grid gap-1 text-xs font-medium">
            {t('settings.planModelRules.plan')}
            <Input list={planListId} value={row.plan} placeholder="free" onChange={event => edit(row.key, { plan: event.target.value })} />
          </label>
          <div className="grid gap-1 text-xs font-medium">
            <label htmlFor={planListId + '-models-' + row.key}>{t('settings.planModelRules.models')}</label>
            <textarea
              id={planListId + '-models-' + row.key}
              rows={2}
              value={row.models}
              placeholder={t('settings.planModelRules.modelsHint')}
              onChange={event => edit(row.key, { models: event.target.value })}
              className="w-full resize-y rounded-md border border-input bg-background px-3 py-2 font-mono text-sm focus-visible:border-ring focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
            />
          </div>
          <Button type="button" variant="ghost" size="sm" className="justify-self-start sm:mt-5" onClick={() => update(rows.filter(item => item.key !== row.key))}>
            <Trash2 aria-hidden="true" className="size-3.5" />
            {t('common.delete')}
          </Button>
        </div>
      ))}
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" size="sm" onClick={() => update([...rows, { key: 'new-' + nextID.current++, plan: '', models: '' }])}>
          <Plus aria-hidden="true" className="size-3.5" />
          {t('settings.planModelRules.add')}
        </Button>
        {draft !== null ? (
          <>
            <Button type="button" size="sm" onClick={() => void save()}>{saving ? t('common.saving') : t('common.save')}</Button>
            <Button type="button" variant="ghost" size="sm" onClick={() => { setDraft(null); setError('') }}>{t('common.cancel')}</Button>
          </>
        ) : null}
      </div>
    </fieldset>
  )
}
