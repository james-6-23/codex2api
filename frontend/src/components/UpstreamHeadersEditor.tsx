import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { MAX_UPSTREAM_HEADERS, type HeaderRow } from '../lib/upstreamHeaders'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

export default function UpstreamHeadersEditor({
  rows, onChange, disabled, errorIndex, errorMessage,
}: {
  rows: HeaderRow[]
  onChange: (rows: HeaderRow[]) => void
  disabled: boolean
  errorIndex?: number
  errorMessage?: string
}) {
  const { t } = useTranslation()
  const replace = (index: number, row: HeaderRow) => {
    const next = [...rows]
    next[index] = row
    onChange(next)
  }

  return (
    <div className="space-y-3">
      <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.headers.restrictions')}</p>
      {rows.map(([name, value], index) => (
        <div key={index} className="space-y-1">
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto]">
            <label className="min-w-0 space-y-1 text-xs font-medium max-sm:col-span-2">
              <span className={index ? 'sm:sr-only' : ''}>{t('settings.headers.name')}</span>
              <Input
                className="font-mono"
                value={name}
                placeholder="X-Project"
                autoComplete="off"
                spellCheck={false}
                onChange={e => replace(index, [e.target.value, value])}
                disabled={disabled}
              />
            </label>
            <label className="min-w-0 space-y-1 text-xs font-medium">
              <span className={index ? 'sm:sr-only' : ''}>{t('settings.headers.value')}</span>
              <Input
                className="font-mono"
                value={value}
                placeholder="my-project"
                autoComplete="off"
                spellCheck={false}
                onChange={e => replace(index, [name, e.target.value])}
                disabled={disabled}
              />
            </label>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={`${t('common.delete')} ${name || index + 1}`}
              className="text-muted-foreground hover:text-destructive"
              disabled={disabled}
              onClick={() => onChange(rows.filter((_, i) => i !== index))}
            >
              <Trash2 className="size-4" />
            </Button>
          </div>
          {index === errorIndex && <p className="text-xs text-destructive" role="alert">{errorMessage}</p>}
        </div>
      ))}
      <div className="flex flex-wrap items-center gap-3">
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={disabled || rows.length >= MAX_UPSTREAM_HEADERS}
          onClick={() => onChange([...rows, ['', '']])}
        >
          <Plus className="size-4" />
          {t('settings.headers.add')}
        </Button>
        <span className="text-xs tabular-nums text-muted-foreground">{rows.length} / {MAX_UPSTREAM_HEADERS}</span>
      </div>
    </div>
  )
}
