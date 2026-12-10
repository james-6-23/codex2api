import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, Loader2, Trash2 } from 'lucide-react'
import { api, type IPGeoDatabaseStatus } from '../api'
import { useToast } from '../hooks/useToast'
import { formatBytes } from '../lib/imageStudioMedia'
import { formatBeijingTime } from '../utils/time'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

// IP 归属地离线数据：不随源码/发行包分发，管理员在这里按需下载安装（存数据库，多副本共享）。
export default function IPGeoDatabasePanel() {
  const { t } = useTranslation()
  const { showToast } = useToast()
  const [status, setStatus] = useState<IPGeoDatabaseStatus | null>(null)
  const [url, setURL] = useState('')
  const [busy, setBusy] = useState<'update' | 'delete' | null>(null)

  useEffect(() => {
    let cancelled = false
    api.getIPGeoDatabase()
      .then((next) => {
        if (!cancelled) setStatus(next)
      })
      .catch(() => {
        // 仅用于展示状态；加载失败时仍可直接点下载。
      })
    return () => {
      cancelled = true
    }
  }, [])

  const update = async () => {
    setBusy('update')
    try {
      const result = await api.updateIPGeoDatabase(url.trim())
      setStatus(result)
      showToast(result.updated ? t('settings.ipGeo.updated') : t('settings.ipGeo.upToDate'))
    } catch (error) {
      showToast(error instanceof Error ? error.message : t('settings.ipGeo.updateFailed'), 'error')
    } finally {
      setBusy(null)
    }
  }

  const remove = async () => {
    if (!window.confirm(t('settings.ipGeo.deleteConfirm'))) return
    setBusy('delete')
    try {
      setStatus(await api.deleteIPGeoDatabase())
      showToast(t('settings.ipGeo.deleted'))
    } catch (error) {
      showToast(error instanceof Error ? error.message : t('settings.ipGeo.updateFailed'), 'error')
    } finally {
      setBusy(null)
    }
  }

  return (
    <div className="space-y-3">
      <div className="rounded-xl border border-border bg-background/60 px-3 py-2.5 text-xs text-muted-foreground">
        {status?.installed ? (
          <div className="grid gap-1 sm:grid-cols-2">
            <span>{t('settings.ipGeo.statusInstalled')} · {formatBytes(status.size_bytes)}</span>
            <span>{t('settings.ipGeo.installedAt')}: {formatBeijingTime(status.installed_at)}</span>
            {status.created_at ? (
              <span>{t('settings.ipGeo.builtAt')}: {formatBeijingTime(new Date(status.created_at * 1000).toISOString())}</span>
            ) : null}
            <span className="truncate font-mono" title={status.source_url}>{status.source_url}</span>
          </div>
        ) : (
          <span>{t('settings.ipGeo.statusMissing')}</span>
        )}
      </div>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input
          value={url}
          placeholder={status?.default_url ?? t('settings.ipGeo.urlPlaceholder')}
          onChange={(e) => setURL(e.target.value)}
          className="font-mono text-xs"
        />
        <div className="flex shrink-0 gap-2">
          <Button type="button" onClick={update} disabled={busy !== null}>
            {busy === 'update' ? <Loader2 className="size-4 animate-spin" /> : <Download className="size-4" />}
            {status?.installed ? t('settings.ipGeo.update') : t('settings.ipGeo.download')}
          </Button>
          {status?.installed && (
            <Button type="button" variant="outline" onClick={remove} disabled={busy !== null}>
              {busy === 'delete' ? <Loader2 className="size-4 animate-spin" /> : <Trash2 className="size-4" />}
              {t('settings.ipGeo.delete')}
            </Button>
          )}
        </div>
      </div>
      <p className="text-[11px] leading-relaxed text-muted-foreground">{t('settings.ipGeo.urlHint')}</p>
    </div>
  )
}
