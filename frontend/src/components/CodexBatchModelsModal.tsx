import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { isValidCodexModelID } from '@/lib/codexModelAllowlists'
import Modal from './Modal'

export type CodexBatchScope = 'selected' | 'filtered'
export type CodexBatchModelChange = { action: 'set'; models: string[] } | { action: 'sync' }

export default function CodexBatchModelsModal({ initialScope, selectedCount, filteredCount, busy, onClose, onApply }: {
  initialScope: CodexBatchScope
  selectedCount: number
  filteredCount: number
  busy: boolean
  onClose: () => void
  onApply: (scope: CodexBatchScope, change: CodexBatchModelChange) => void
}) {
  const { t } = useTranslation()
  const [scope, setScope] = useState(initialScope)
  const [action, setAction] = useState<'set' | 'sync' | 'clear'>('set')
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const count = scope === 'selected' ? selectedCount : filteredCount
  const apply = () => {
    if (action === 'sync') { onApply(scope, { action }); return }
    const models = action === 'clear' ? [] : text.split(/[,\n]/).map(id => id.trim()).filter(Boolean)
    const invalid = models.find(id => !isValidCodexModelID(id))
    if (invalid || (action === 'set' && !models.length) || new Set(models.map(id => id.toLowerCase())).size > 200) {
      setError(t('accounts.batchModels.invalid'))
      return
    }
    onApply(scope, { action: 'set', models })
  }
  return (
    <Modal show title={t('accounts.batchModels.title')} onClose={() => { if (!busy) onClose() }} footer={
      <>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t('common.cancel')}</Button>
        <Button disabled={busy || !count} onClick={apply}>{busy ? t('common.saving') : t('accounts.batchModels.apply', { count })}</Button>
      </>
    }>
      <fieldset disabled={busy} className="space-y-4 text-sm">
        <fieldset className="space-y-1.5">
          <legend className="mb-1 font-medium">{t('accounts.batchModels.scope')}</legend>
          {(['selected', 'filtered'] as const).map(item => (
            <label key={item} className="flex items-center gap-2">
              <input type="radio" name="codex-model-target" checked={scope === item} disabled={item === 'selected' ? !selectedCount : !filteredCount} onChange={() => setScope(item)} />
              {t(`accounts.batchModels.${item}`, { count: item === 'selected' ? selectedCount : filteredCount })}
            </label>
          ))}
        </fieldset>
        <fieldset className="space-y-1.5">
          <legend className="mb-1 font-medium">{t('accounts.batchModels.action')}</legend>
          {(['set', 'sync', 'clear'] as const).map(item => (
            <label key={item} className="flex items-center gap-2">
              <input type="radio" name="codex-model-action" checked={action === item} onChange={() => { setAction(item); setError('') }} />
              {t(`accounts.batchModels.${item}`)}
            </label>
          ))}
        </fieldset>
        {action === 'set' ? (
          <label className="grid gap-1.5 font-medium">
            {t('settings.planModelRules.models')}
            <textarea
              aria-label={t('settings.planModelRules.models')}
              className="min-h-20 rounded-md border border-input bg-background px-3 py-2 font-mono text-sm font-normal focus-visible:outline-ring"
              placeholder={t('settings.planModelRules.modelsHint')}
              value={text} onChange={event => { setText(event.target.value); setError('') }}
            />
          </label>
        ) : null}
        <p className="text-xs leading-relaxed text-muted-foreground">{t(`accounts.batchModels.${action}Hint`)}</p>
        {error ? <p role="alert" className="text-xs text-destructive">{error}</p> : null}
      </fieldset>
    </Modal>
  )
}
