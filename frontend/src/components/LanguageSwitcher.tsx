import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Check, Languages, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { setAppLanguage } from '@/i18n'
import {
  SUPPORTED_LANGUAGES,
  getLanguageOption,
  type AppLanguage,
} from '@/lib/i18nLanguages'
import { cn } from '@/lib/utils'

interface MenuPosition {
  top: number
  left: number
  openUp: boolean
}

const MENU_WIDTH = 168
const MENU_HEIGHT = 184
const GAP = 8
const VIEWPORT_PADDING = 8

export default function LanguageSwitcher({
  variant = 'ghost',
  align = 'end',
  iconClassName = 'size-[18px]',
  className,
}: {
  variant?: 'ghost' | 'outline'
  align?: 'start' | 'end'
  iconClassName?: string
  className?: string
}) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)
  const [switching, setSwitching] = useState<AppLanguage | null>(null)
  const [position, setPosition] = useState<MenuPosition | null>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)

  const current = getLanguageOption(i18n.language)

  const computePosition = useCallback(() => {
    const trigger = triggerRef.current
    if (!trigger) return
    const rect = trigger.getBoundingClientRect()
    const vw = window.innerWidth
    const vh = window.innerHeight
    const spaceBelow = vh - rect.bottom - GAP - VIEWPORT_PADDING
    const spaceAbove = rect.top - GAP - VIEWPORT_PADDING
    const openUp = spaceBelow < MENU_HEIGHT && spaceAbove > spaceBelow
    const top = openUp
      ? Math.max(VIEWPORT_PADDING, rect.top - GAP - MENU_HEIGHT)
      : Math.min(vh - MENU_HEIGHT - VIEWPORT_PADDING, rect.bottom + GAP)
    const desiredLeft = align === 'start' ? rect.left : rect.right - MENU_WIDTH
    const left = Math.min(
      Math.max(VIEWPORT_PADDING, desiredLeft),
      vw - MENU_WIDTH - VIEWPORT_PADDING,
    )
    setPosition({ top, left, openUp })
  }, [align])

  useLayoutEffect(() => {
    if (!open) {
      setPosition(null)
      return
    }
    computePosition()
  }, [open, computePosition])

  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      const target = event.target as Node | null
      if (!target) return
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) {
        return
      }
      setOpen(false)
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation()
        setOpen(false)
        triggerRef.current?.focus()
      }
    }
    const onResize = () => computePosition()
    document.addEventListener('mousedown', onPointerDown)
    document.addEventListener('touchstart', onPointerDown)
    document.addEventListener('keydown', onKeyDown)
    window.addEventListener('resize', onResize)
    window.addEventListener('scroll', onResize, true)
    return () => {
      document.removeEventListener('mousedown', onPointerDown)
      document.removeEventListener('touchstart', onPointerDown)
      document.removeEventListener('keydown', onKeyDown)
      window.removeEventListener('resize', onResize)
      window.removeEventListener('scroll', onResize, true)
    }
  }, [open, computePosition])

  const handleSelect = async (lang: AppLanguage) => {
    if (lang === current.code) {
      setOpen(false)
      return
    }
    setSwitching(lang)
    try {
      await setAppLanguage(lang)
    } finally {
      setSwitching(null)
      setOpen(false)
    }
  }

  const label = `${t('common.switchLanguage', { defaultValue: 'Switch language' })} (${current.label})`

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        onClick={() => setOpen((prev) => !prev)}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={label}
        title={label}
        className={cn(
          'inline-flex shrink-0 cursor-pointer items-center justify-center transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring',
          variant === 'outline'
            ? 'size-8 rounded-lg border border-input bg-background text-foreground shadow-xs hover:bg-accent hover:text-accent-foreground dark:bg-input/30 dark:hover:bg-input/50'
            : 'size-9 rounded-lg text-muted-foreground hover:bg-muted/70 hover:text-foreground',
          open && 'bg-muted/80 text-foreground',
          className,
        )}
      >
        {switching ? (
          <Loader2 className={cn('animate-spin', iconClassName)} />
        ) : (
          <Languages className={iconClassName} />
        )}
      </button>

      {open &&
        position &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={menuRef}
            role="menu"
            data-select-dropdown="true"
            aria-label={t('common.language', { defaultValue: 'Language' })}
            style={{
              position: 'fixed',
              top: position.top,
              left: position.left,
              width: MENU_WIDTH,
              zIndex: 80,
            }}
            className="rounded-xl border border-border/80 bg-popover p-1.5 text-popover-foreground shadow-lg ring-1 ring-black/5 dark:border-white/12 dark:shadow-2xl"
          >
            <div className="px-2 py-1 text-[10.5px] font-semibold tracking-wide text-muted-foreground">
              {t('common.language', { defaultValue: 'Language' })}
            </div>
            <div className="space-y-0.5">
              {SUPPORTED_LANGUAGES.map((opt) => {
                const active = opt.code === current.code
                const loading = switching === opt.code
                return (
                  <button
                    key={opt.code}
                    type="button"
                    role="menuitemradio"
                    aria-checked={active}
                    disabled={Boolean(switching)}
                    onClick={() => void handleSelect(opt.code)}
                    className={cn(
                      'flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring',
                      active
                        ? 'bg-primary/10 font-semibold text-primary'
                        : 'text-foreground hover:bg-accent hover:text-accent-foreground',
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <span
                        className={cn(
                          'inline-flex h-4.5 w-6 shrink-0 items-center justify-center rounded border font-mono text-[10px] font-semibold',
                          active
                            ? 'border-primary/30 bg-primary/10 text-primary'
                            : 'border-border/80 bg-muted/50 text-muted-foreground',
                        )}
                      >
                        {opt.shortLabel}
                      </span>
                      <span className="truncate">{opt.label}</span>
                    </span>
                    {loading ? (
                      <Loader2 className="size-3.5 shrink-0 animate-spin text-primary" />
                    ) : active ? (
                      <Check className="size-3.5 shrink-0 text-primary" />
                    ) : null}
                  </button>
                )
              })}
            </div>
          </div>,
          document.body,
        )}
    </>
  )
}
