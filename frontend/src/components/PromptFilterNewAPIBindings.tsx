import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  AlertTriangle,
  Check,
  Copy,
  KeyRound,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { api } from '../api'
import { useConfirmDialog } from '../hooks/useConfirmDialog'
import { useToast } from '../hooks/useToast'
import type {
  APIKeyRow,
  PromptFilterNewAPIBinding,
  PromptFilterScope,
} from '../types'
import { getErrorMessage } from '../utils/error'
import { formatBeijingTime } from '../utils/time'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'

type BindingForm = {
  apiKeyId: string
  platformCode: string
  platformName: string
  enabled: boolean
  requireSignedIdentity: boolean
  promptFilterScope: PromptFilterScope
}

const emptyBindingForm: BindingForm = {
  apiKeyId: '',
  platformCode: '',
  platformName: '',
  enabled: true,
  requireSignedIdentity: false,
  promptFilterScope: 'inherit',
}

function apiKeyLabel(apiKey: APIKeyRow, t: TFunction): string {
  return `#${apiKey.id} ${apiKey.name || t('promptFilter.newapi.bindings.unnamedKey')} · ${apiKey.key || t('promptFilter.newapi.bindings.masked')}`
}

function BindingSwitch({
  label,
  description,
  checked,
  onCheckedChange,
}: {
  label: string
  description: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <label className="flex items-start justify-between gap-4 rounded-lg border border-border/70 bg-muted/20 p-3">
      <span className="min-w-0">
        <span className="block text-sm font-medium text-foreground">{label}</span>
        <span className="mt-1 block text-xs leading-5 text-muted-foreground">{description}</span>
      </span>
      <Switch checked={checked} onCheckedChange={onCheckedChange} className="mt-0.5" />
    </label>
  )
}

function BindingFormFields({
  form,
  setForm,
  apiKeys,
  editing,
}: {
  form: BindingForm
  setForm: (next: BindingForm) => void
  apiKeys: APIKeyRow[]
  editing: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <label className="space-y-1.5 sm:col-span-2">
          <span className="text-sm font-medium">Codex2API Key</span>
          <Select
            value={form.apiKeyId}
            disabled={editing}
            placeholder={t('promptFilter.newapi.bindings.selectKeyPlaceholder')}
            onValueChange={(apiKeyId) => setForm({ ...form, apiKeyId })}
            options={apiKeys.map((apiKey) => ({ value: String(apiKey.id), label: apiKeyLabel(apiKey, t) }))}
          />
          <span className="block text-xs leading-5 text-muted-foreground">
            {t('promptFilter.newapi.bindings.keyHint')}
          </span>
        </label>
        <label className="space-y-1.5">
          <span className="text-sm font-medium">{t('promptFilter.newapi.bindings.platformCode')}</span>
          <Input
            value={form.platformCode}
            placeholder={t('promptFilter.newapi.bindings.platformCodePlaceholder')}
            maxLength={32}
            onChange={(event) => setForm({
              ...form,
              platformCode: event.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, ''),
            })}
          />
          <span className="block text-xs leading-5 text-muted-foreground">{t('promptFilter.newapi.bindings.platformCodeHint')}</span>
        </label>
        <label className="space-y-1.5">
          <span className="text-sm font-medium">{t('promptFilter.newapi.bindings.platformName')}</span>
          <Input
            value={form.platformName}
            placeholder={t('promptFilter.newapi.bindings.platformNamePlaceholder')}
            maxLength={255}
            onChange={(event) => setForm({ ...form, platformName: event.target.value })}
          />
        </label>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <BindingSwitch
          label={t('promptFilter.newapi.bindings.enableLabel')}
          description={t('promptFilter.newapi.bindings.enableDesc')}
          checked={form.enabled}
          onCheckedChange={(enabled) => setForm({ ...form, enabled })}
        />
        <BindingSwitch
          label={t('promptFilter.newapi.bindings.requireSignedLabel')}
          description={t('promptFilter.newapi.bindings.requireSignedDesc')}
          checked={form.requireSignedIdentity}
          onCheckedChange={(requireSignedIdentity) => setForm({ ...form, requireSignedIdentity })}
        />
      </div>
      <label className="block space-y-1.5 rounded-lg border border-border/70 bg-muted/20 p-3">
        <span className="text-sm font-medium">{t('promptFilter.newapi.bindings.scopeLabel')}</span>
        <Select
          value={form.promptFilterScope}
          onValueChange={(promptFilterScope) => setForm({ ...form, promptFilterScope: promptFilterScope as PromptFilterScope })}
          options={[
            { value: 'inherit', label: t('promptFilter.newapi.bindings.scopeInherit') },
            { value: 'local_only', label: t('promptFilter.newapi.bindings.scopeLocalOnly') },
            { value: 'off', label: t('promptFilter.newapi.bindings.scopeOff') },
          ]}
        />
        <span className="block text-xs leading-5 text-muted-foreground">
          {t('promptFilter.newapi.bindings.scopeHint')}
        </span>
      </label>
    </div>
  )
}

export default function PromptFilterNewAPIBindings() {
  const { t } = useTranslation()
  const [apiKeys, setAPIKeys] = useState<APIKeyRow[]>([])
  const [bindings, setBindings] = useState<PromptFilterNewAPIBinding[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [createForm, setCreateForm] = useState<BindingForm>(emptyBindingForm)
  const [editing, setEditing] = useState<PromptFilterNewAPIBinding | null>(null)
  const [editForm, setEditForm] = useState<BindingForm>(emptyBindingForm)
  const [rotating, setRotating] = useState<PromptFilterNewAPIBinding | null>(null)
  const [graceSeconds, setGraceSeconds] = useState('300')
  const [saving, setSaving] = useState(false)
  const [secretReveal, setSecretReveal] = useState<{ platformName: string; secret: string } | null>(null)
  const [secretCopied, setSecretCopied] = useState(false)
  const [secretCloseConfirmOpen, setSecretCloseConfirmOpen] = useState(false)
  const { showToast } = useToast()
  const { confirm, confirmDialog } = useConfirmDialog()

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const [keyResult, bindingResult] = await Promise.all([
        api.getAPIKeys({ view: 'lite' }),
        api.getPromptFilterNewAPIBindings(),
      ])
      setAPIKeys(keyResult.keys ?? [])
      setBindings(bindingResult.bindings ?? [])
    } catch (loadError) {
      setError(getErrorMessage(loadError))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { void load() }, [load])

  const boundKeyIDs = useMemo(() => new Set(bindings.map((binding) => binding.api_key_id)), [bindings])
  const availableAPIKeys = useMemo(
    () => apiKeys.filter((apiKey) => !boundKeyIDs.has(apiKey.id)),
    [apiKeys, boundKeyIDs],
  )
  const apiKeyByID = useMemo(() => new Map(apiKeys.map((apiKey) => [apiKey.id, apiKey])), [apiKeys])

  const openCreate = () => {
    const firstAvailable = availableAPIKeys[0]
    setCreateForm({ ...emptyBindingForm, apiKeyId: firstAvailable ? String(firstAvailable.id) : '' })
    setCreateOpen(true)
  }

  const openEdit = (binding: PromptFilterNewAPIBinding) => {
    setEditForm({
      apiKeyId: String(binding.api_key_id),
      platformCode: binding.platform_code,
      platformName: binding.platform_name,
      enabled: binding.enabled,
      requireSignedIdentity: binding.require_signed_identity,
      promptFilterScope: binding.prompt_filter_scope || 'inherit',
    })
    setEditing(binding)
  }

  const revealSecret = (platformName: string, secret?: string) => {
    if (!secret) {
      showToast(t('promptFilter.newapi.bindings.secretMissing'), 'error')
      return
    }
    setSecretCopied(false)
    setSecretReveal({ platformName, secret })
  }

  const createBinding = async () => {
    const apiKeyId = Number(createForm.apiKeyId)
    if (!Number.isInteger(apiKeyId) || apiKeyId <= 0 || !createForm.platformCode.trim()) {
      showToast(t('promptFilter.newapi.bindings.createValidation'), 'error')
      return
    }
    if (createForm.promptFilterScope === 'off') {
      const approved = await confirm({
        title: t('promptFilter.newapi.bindings.skipAllTitle'),
        description: t('promptFilter.newapi.bindings.skipAllCreateDesc'),
        confirmText: t('promptFilter.newapi.bindings.skipAllConfirm'),
        tone: 'warning',
      })
      if (!approved) return
    }
    setSaving(true)
    try {
      const result = await api.createPromptFilterNewAPIBinding({
        api_key_id: apiKeyId,
        platform_code: createForm.platformCode.trim(),
        platform_name: createForm.platformName.trim(),
        enabled: createForm.enabled,
        require_signed_identity: createForm.requireSignedIdentity,
        prompt_filter_scope: createForm.promptFilterScope,
      })
      setCreateOpen(false)
      await load()
      revealSecret(result.platform_name || result.platform_code, result.secret)
    } catch (createError) {
      showToast(getErrorMessage(createError), 'error')
    } finally {
      setSaving(false)
    }
  }

  const updateBinding = async () => {
    if (!editing || !editForm.platformCode.trim()) return
    if (!editing.require_signed_identity && editForm.requireSignedIdentity) {
      const approved = await confirm({
        title: t('promptFilter.newapi.bindings.requireSignedTitle'),
        description: (
          <span>
            {t('promptFilter.newapi.bindings.requireSignedConfirmDesc', { name: editForm.platformName.trim() || editForm.platformCode.trim() })}
          </span>
        ),
        confirmText: t('promptFilter.newapi.bindings.requireSignedConfirm'),
        tone: 'warning',
      })
      if (!approved) return
    }
    if (editing.prompt_filter_scope !== 'off' && editForm.promptFilterScope === 'off') {
      const approved = await confirm({
        title: t('promptFilter.newapi.bindings.skipAllTitle'),
        description: t('promptFilter.newapi.bindings.skipAllUpdateDesc'),
        confirmText: t('promptFilter.newapi.bindings.skipAllConfirm'),
        tone: 'warning',
      })
      if (!approved) return
    }
    setSaving(true)
    try {
      await api.updatePromptFilterNewAPIBinding(editing.api_key_id, {
        platform_code: editForm.platformCode.trim(),
        platform_name: editForm.platformName.trim(),
        enabled: editForm.enabled,
        require_signed_identity: editForm.requireSignedIdentity,
        prompt_filter_scope: editForm.promptFilterScope,
      })
      setEditing(null)
      await load()
      showToast(t('promptFilter.newapi.bindings.updated'))
    } catch (updateError) {
      showToast(getErrorMessage(updateError), 'error')
    } finally {
      setSaving(false)
    }
  }

  const rotateSecret = async () => {
    if (!rotating) return
    const grace = Number(graceSeconds)
    if (!Number.isInteger(grace) || grace < 60 || grace > 86400) {
      showToast(t('promptFilter.newapi.bindings.graceInvalid'), 'error')
      return
    }
    setSaving(true)
    try {
      const result = await api.generatePromptFilterNewAPIBindingSecret(rotating.api_key_id, grace)
      setRotating(null)
      await load()
      revealSecret(result.platform_name || result.platform_code, result.secret)
    } catch (rotateError) {
      showToast(getErrorMessage(rotateError), 'error')
    } finally {
      setSaving(false)
    }
  }

  const deleteBinding = async (binding: PromptFilterNewAPIBinding) => {
    const approved = await confirm({
      title: t('promptFilter.newapi.bindings.deleteTitle', { name: binding.platform_name || binding.platform_code }),
      description: (
        <span>
          {t('promptFilter.newapi.bindings.deleteDesc', { id: binding.api_key_id })}
        </span>
      ),
      confirmText: t('promptFilter.newapi.bindings.deleteConfirm'),
      tone: 'destructive',
      confirmVariant: 'destructive',
    })
    if (!approved) return
    try {
      await api.deletePromptFilterNewAPIBinding(binding.api_key_id)
      await load()
      showToast(t('promptFilter.newapi.bindings.deleted'))
    } catch (deleteError) {
      showToast(getErrorMessage(deleteError), 'error')
    }
  }

  const copySecret = async () => {
    if (!secretReveal) return
    try {
      await navigator.clipboard.writeText(secretReveal.secret)
      setSecretCopied(true)
      showToast(t('promptFilter.newapi.bindings.secretCopied'))
    } catch {
      showToast(t('promptFilter.newapi.bindings.copySecretFailed'), 'error')
    }
  }

  const requestCloseSecretReveal = () => {
    if (!secretReveal) return
    setSecretCloseConfirmOpen(true)
  }

  const confirmCloseSecretReveal = () => {
    setSecretCloseConfirmOpen(false)
    setSecretReveal(null)
    setSecretCopied(false)
  }

  return (
    <>
      <section aria-labelledby="newapi-key-bindings-title" className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <div className="flex items-center gap-2">
              <KeyRound className="size-5 text-primary" />
              <h4 id="newapi-key-bindings-title" className="text-sm font-semibold">{t('promptFilter.newapi.bindings.title')}</h4>
            </div>
            <p className="mt-1 text-sm leading-6 text-muted-foreground">
              {t('promptFilter.newapi.bindings.description')}
            </p>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={`size-4 ${loading ? 'animate-spin' : ''}`} />
              {t('common.refresh')}
            </Button>
            <Button size="sm" onClick={openCreate} disabled={loading || availableAPIKeys.length === 0}>
              <Plus className="size-4" />
              {t('promptFilter.newapi.bindings.add')}
            </Button>
          </div>
        </div>

        <div className="flex items-start gap-3 rounded-lg border border-sky-500/25 bg-sky-500/[0.06] p-3">
          <ShieldCheck className="mt-0.5 size-5 shrink-0 text-sky-600 dark:text-sky-300" />
          <div className="text-sm leading-6">
            <div className="font-medium">{t('promptFilter.newapi.bindings.noticeTitle')}</div>
            <div className="text-muted-foreground">
              {t('promptFilter.newapi.bindings.noticeDesc')}
            </div>
          </div>
        </div>

        {error ? (
          <div className="flex items-center justify-between gap-3 rounded-lg border border-destructive/25 bg-destructive/[0.05] p-3 text-sm text-destructive">
            <span>{error}</span>
            <Button variant="outline" size="sm" onClick={() => void load()}>{t('common.retry')}</Button>
          </div>
        ) : null}

        {loading ? (
          <div className="flex min-h-28 items-center justify-center gap-2 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />{t('promptFilter.newapi.bindings.loading')}
          </div>
        ) : bindings.length === 0 ? (
          <div className="rounded-lg border border-dashed border-border p-7 text-center">
            <div className="text-sm font-medium">{t('promptFilter.newapi.bindings.emptyTitle')}</div>
            <p className="mt-1 text-xs leading-5 text-muted-foreground">
              {t('promptFilter.newapi.bindings.emptyDesc')}
            </p>
            <Button className="mt-4" size="sm" onClick={openCreate} disabled={availableAPIKeys.length === 0}>
              <Plus className="size-4" />{t('promptFilter.newapi.bindings.addFirst')}
            </Button>
            {availableAPIKeys.length === 0 ? <p className="mt-2 text-xs text-amber-600">{t('promptFilter.newapi.bindings.noAvailableKeys')}</p> : null}
          </div>
        ) : (
            <div className="overflow-x-auto rounded-lg border border-border">
              <table className="w-full min-w-[860px] text-sm">
                <thead className="bg-muted/50 text-left text-xs text-muted-foreground">
                  <tr>
                    <th className="px-3 py-2.5 font-medium">{t('promptFilter.newapi.bindings.colPlatform')}</th>
                    <th className="px-3 py-2.5 font-medium">Codex2API Key</th>
                    <th className="px-3 py-2.5 font-medium">{t('promptFilter.newapi.bindings.colStatus')}</th>
                    <th className="px-3 py-2.5 font-medium">{t('promptFilter.newapi.bindings.colSecret')}</th>
                    <th className="px-3 py-2.5 font-medium">{t('promptFilter.newapi.bindings.colUpdatedAt')}</th>
                    <th className="px-3 py-2.5 text-right font-medium">{t('common.actions')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {bindings.map((binding) => {
                    const apiKey = apiKeyByID.get(binding.api_key_id)
                    return (
                      <tr key={binding.api_key_id} className="align-top">
                        <td className="px-3 py-3">
                          <div className="font-medium">{binding.platform_name || binding.platform_code}</div>
                          <div className="mt-0.5 font-mono text-xs text-muted-foreground">{binding.platform_code}</div>
                        </td>
                        <td className="px-3 py-3">
                          <div className="font-medium">#{binding.api_key_id} {apiKey?.name || t('promptFilter.newapi.bindings.keyMissing')}</div>
                          <div className="mt-0.5 font-mono text-xs text-muted-foreground">{apiKey?.key || '—'}</div>
                        </td>
                        <td className="px-3 py-3">
                          <div className="flex flex-wrap gap-1.5">
                            <Badge variant={binding.enabled ? 'default' : 'outline'}>{binding.enabled ? t('promptFilter.newapi.bindings.statusEnabled') : t('promptFilter.newapi.bindings.statusDisabled')}</Badge>
                            <Badge variant={binding.require_signed_identity ? 'default' : 'outline'}>
                              {binding.require_signed_identity ? t('promptFilter.newapi.bindings.badgeRequireSigned') : t('promptFilter.newapi.bindings.badgeNotRequireSigned')}
                            </Badge>
                            <Badge variant={binding.prompt_filter_scope === 'off' ? 'destructive' : 'outline'}>
                              {binding.prompt_filter_scope === 'local_only'
                                ? t('promptFilter.newapi.bindings.badgeLocalOnly')
                                : binding.prompt_filter_scope === 'off'
                                  ? t('promptFilter.newapi.bindings.badgeSkip')
                                  : t('promptFilter.newapi.bindings.badgeInherit')}
                            </Badge>
                          </div>
                        </td>
                        <td className="px-3 py-3">
                          <div className="font-mono text-xs">{binding.secret_configured ? binding.secret_masked : t('promptFilter.newapi.bindings.notConfigured')}</div>
                          {binding.previous_secret_active ? (
                            <div className="mt-1 text-xs text-amber-600">
                              {t('promptFilter.newapi.bindings.graceUntil', { time: formatBeijingTime(binding.previous_secret_expires_at) })}
                            </div>
                          ) : null}
                        </td>
                        <td className="whitespace-nowrap px-3 py-3 text-xs text-muted-foreground">{formatBeijingTime(binding.updated_at)}</td>
                        <td className="px-3 py-3">
                          <div className="flex justify-end gap-1.5">
                            <Button variant="outline" size="sm" onClick={() => openEdit(binding)}>
                              <Pencil className="size-3.5" />{t('common.edit')}
                            </Button>
                            <Button variant="outline" size="sm" onClick={() => { setGraceSeconds('300'); setRotating(binding) }}>
                              <RefreshCw className="size-3.5" />{t('promptFilter.newapi.bindings.rotate')}
                            </Button>
                            <Button variant="ghost" size="icon" className="text-destructive" aria-label={t('promptFilter.newapi.bindings.deleteAria')} onClick={() => void deleteBinding(binding)}>
                              <Trash2 className="size-4" />
                            </Button>
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
        )}
      </section>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t('promptFilter.newapi.bindings.createTitle')}</DialogTitle>
            <DialogDescription>{t('promptFilter.newapi.bindings.createDesc')}</DialogDescription>
          </DialogHeader>
          <BindingFormFields form={createForm} setForm={setCreateForm} apiKeys={availableAPIKeys} editing={false} />
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>{t('common.cancel')}</Button>
            <Button onClick={() => void createBinding()} disabled={saving || !createForm.apiKeyId || !createForm.platformCode.trim()}>
              {saving ? <Loader2 className="size-4 animate-spin" /> : <Plus className="size-4" />}
              {t('promptFilter.newapi.bindings.createSubmit')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(editing)} onOpenChange={(open) => { if (!open && !saving) setEditing(null) }}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t('promptFilter.newapi.bindings.editTitle')}</DialogTitle>
            <DialogDescription>{t('promptFilter.newapi.bindings.editDesc')}</DialogDescription>
          </DialogHeader>
          <BindingFormFields form={editForm} setForm={setEditForm} apiKeys={apiKeys.filter((key) => key.id === editing?.api_key_id)} editing />
          <DialogFooter>
            <Button variant="outline" onClick={() => setEditing(null)} disabled={saving}>{t('common.cancel')}</Button>
            <Button onClick={() => void updateBinding()} disabled={saving || !editForm.platformCode.trim()}>
              {saving ? <Loader2 className="size-4 animate-spin" /> : <Check className="size-4" />}
              {t('promptFilter.newapi.bindings.saveChanges')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(rotating)} onOpenChange={(open) => { if (!open && !saving) setRotating(null) }}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t('promptFilter.newapi.bindings.rotateTitle', { name: rotating?.platform_name || rotating?.platform_code })}</DialogTitle>
            <DialogDescription>{t('promptFilter.newapi.bindings.rotateDesc')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <label className="space-y-1.5">
              <span className="text-sm font-medium">{t('promptFilter.newapi.bindings.graceLabel')}</span>
              <Input type="number" min={60} max={86400} step={1} value={graceSeconds} onChange={(event) => setGraceSeconds(event.target.value)} />
              <span className="block text-xs leading-5 text-muted-foreground">{t('promptFilter.newapi.bindings.graceHint')}</span>
            </label>
            <div className="flex items-start gap-2 rounded-lg border border-amber-500/25 bg-amber-500/[0.06] p-3 text-sm leading-6">
              <AlertTriangle className="mt-0.5 size-4 shrink-0 text-amber-600" />
              {t('promptFilter.newapi.bindings.rotateWarning')}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRotating(null)} disabled={saving}>{t('common.cancel')}</Button>
            <Button onClick={() => void rotateSecret()} disabled={saving}>
              {saving ? <Loader2 className="size-4 animate-spin" /> : <RefreshCw className="size-4" />}
              {t('promptFilter.newapi.bindings.rotateConfirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(secretReveal)} onOpenChange={(open) => { if (!open) requestCloseSecretReveal() }}>
        <DialogContent
          className="sm:max-w-2xl"
          onEscapeKeyDown={(event) => { event.preventDefault(); requestCloseSecretReveal() }}
          onPointerDownOutside={(event) => { event.preventDefault(); requestCloseSecretReveal() }}
        >
          <DialogHeader>
            <DialogTitle>{t('promptFilter.newapi.bindings.secretTitle', { name: secretReveal?.platformName })}</DialogTitle>
            <DialogDescription>{t('promptFilter.newapi.bindings.secretDesc')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="flex gap-2">
              <Input readOnly value={secretReveal?.secret ?? ''} className="font-mono text-xs" />
              <Button variant="outline" onClick={() => void copySecret()}>
                {secretCopied ? <Check className="size-4" /> : <Copy className="size-4" />}
                {secretCopied ? t('promptFilter.newapi.bindings.copied') : t('promptFilter.newapi.bindings.copySecret')}
              </Button>
            </div>
            <div className="rounded-lg border border-amber-500/25 bg-amber-500/[0.06] p-3 text-sm leading-6 text-amber-800 dark:text-amber-200">
              {t('promptFilter.newapi.bindings.secretOnlyFor', { name: secretReveal?.platformName })}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={requestCloseSecretReveal}>{t('common.close')}</Button>
            <Button onClick={() => void copySecret()}>
              <Copy className="size-4" />{secretCopied ? t('promptFilter.newapi.bindings.copied') : t('promptFilter.newapi.bindings.copyAndConfigure')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={secretCloseConfirmOpen} onOpenChange={setSecretCloseConfirmOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t('promptFilter.newapi.bindings.closeConfirmTitle')}</DialogTitle>
            <DialogDescription>{t('promptFilter.newapi.bindings.closeConfirmDesc')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setSecretCloseConfirmOpen(false)}>{t('promptFilter.newapi.bindings.backToCopy')}</Button>
            <Button variant="destructive" onClick={confirmCloseSecretReveal}>{t('promptFilter.newapi.bindings.closeConfirm')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {confirmDialog}
    </>
  )
}
