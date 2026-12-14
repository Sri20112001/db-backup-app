import { useEffect, useMemo, useRef, useState, type ComponentType } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  Archive,
  Bell,
  Database,
  History,
  LayoutDashboard,
  Moon,
  PlugZap,
  RotateCcw,
  Search,
  Server,
  Settings,
  SlidersHorizontal,
  Sparkles,
  Sun,
} from 'lucide-react'
import { useUIStore } from '@/store/uiStore'

interface CommandItem {
  id: string
  label: string
  group: 'Navigation' | 'Actions'
  keywords: string
  icon: ComponentType<{ size?: number; className?: string }>
  run: () => void
}

export default function CommandPalette() {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const navigate = useNavigate()
  const { theme, toggleTheme } = useUIStore()

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen((prev) => !prev)
      } else if (e.key === 'Escape') {
        setOpen(false)
      }
    }
    const onOpenEvent = () => setOpen(true)
    window.addEventListener('keydown', onKeyDown)
    window.addEventListener('vg:open-command-palette', onOpenEvent)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      window.removeEventListener('vg:open-command-palette', onOpenEvent)
    }
  }, [])

  useEffect(() => {
    if (open) {
      setQuery('')
      setActiveIndex(0)
      requestAnimationFrame(() => inputRef.current?.focus())
    }
  }, [open])

  const items = useMemo<CommandItem[]>(() => {
    const go = (path: string) => () => {
      setOpen(false)
      navigate(path)
    }
    return [
      { id: 'dashboard', label: 'Dashboard', group: 'Navigation', keywords: 'home overview metrics', icon: LayoutDashboard, run: go('/') },
      { id: 'jobs', label: 'Backup Jobs', group: 'Navigation', keywords: 'schedules backups create', icon: Archive, run: go('/jobs') },
      { id: 'policies', label: 'Backup Policies', group: 'Navigation', keywords: 'retention retry sla', icon: SlidersHorizontal, run: go('/policies') },
      { id: 'history', label: 'History & Runs', group: 'Navigation', keywords: 'logs inspector wasm checksum', icon: History, run: go('/history') },
      { id: 'restores', label: 'Restores', group: 'Navigation', keywords: 'recovery', icon: RotateCcw, run: go('/restores') },
      { id: 'agents', label: 'Agents & Nodes', group: 'Navigation', keywords: 'install enroll token', icon: Server, run: go('/agents') },
      { id: 'connections', label: 'Database Connections', group: 'Navigation', keywords: 'postgres mongodb mssql sql', icon: PlugZap, run: go('/connections') },
      { id: 'storage', label: 'Storage Targets', group: 'Navigation', keywords: 's3 smb local bucket', icon: Database, run: go('/storage') },
      { id: 'alerts', label: 'Alerts', group: 'Navigation', keywords: 'notifications failures', icon: Bell, run: go('/alerts') },
      { id: 'settings', label: 'Organization Settings', group: 'Navigation', keywords: 'members webhooks', icon: Settings, run: go('/settings') },
      {
        id: 'theme',
        label: theme === 'dark' ? 'Switch to Light Mode' : 'Switch to Dark Mode',
        group: 'Actions',
        keywords: 'theme appearance dark light',
        icon: theme === 'dark' ? Sun : Moon,
        run: () => {
          toggleTheme()
          setOpen(false)
        },
      },
      { id: 'onboarding', label: 'Open Setup Wizard', group: 'Actions', keywords: 'onboarding getting started', icon: Sparkles, run: go('/onboarding') },
    ]
  }, [navigate, theme, toggleTheme])

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return items
    return items.filter(
      (item) =>
        item.label.toLowerCase().includes(q) ||
        item.keywords.toLowerCase().includes(q) ||
        item.group.toLowerCase().includes(q),
    )
  }, [items, query])

  if (!open) return null

  const boundedIndex = filtered.length === 0 ? 0 : Math.min(activeIndex, filtered.length - 1)

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActiveIndex((i) => (filtered.length === 0 ? 0 : (i + 1) % filtered.length))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActiveIndex((i) => (filtered.length === 0 ? 0 : (i - 1 + filtered.length) % filtered.length))
    } else if (e.key === 'Enter' && filtered[boundedIndex]) {
      e.preventDefault()
      filtered[boundedIndex].run()
    }
  }

  return (
    <div
      className="fixed inset-0 z-[250] flex items-start justify-center pt-[14vh] px-4"
      role="dialog"
      aria-modal="true"
      aria-label="Command palette"
    >
      <div
        className="fixed inset-0 bg-on-surface/30 backdrop-blur-[2px]"
        onClick={() => setOpen(false)}
        aria-hidden="true"
      />
      <div className="relative w-full max-w-lg bg-surface-container-lowest rounded-xl border border-surface-variant shadow-2xl overflow-hidden">
        <div className="flex items-center gap-2.5 px-4 h-12 border-b border-surface-variant">
          <Search size={16} className="text-on-surface-variant shrink-0" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActiveIndex(0)
            }}
            onKeyDown={handleKeyDown}
            placeholder="Jump to page or run action…"
            className="flex-1 bg-transparent text-[14px] text-on-surface placeholder:text-on-surface-variant focus:outline-none"
          />
          <kbd className="px-1.5 py-0.5 text-[10.5px] font-mono rounded bg-surface-container-high text-on-surface-variant">
            ESC
          </kbd>
        </div>

        <div className="max-h-80 overflow-y-auto py-2">
          {filtered.length === 0 ? (
            <p className="px-4 py-8 text-center text-[13px] text-on-surface-variant">
              No matching pages or actions.
            </p>
          ) : (
            filtered.map((item, idx) => {
              const Icon = item.icon
              const active = idx === boundedIndex
              return (
                <button
                  key={item.id}
                  type="button"
                  onMouseEnter={() => setActiveIndex(idx)}
                  onClick={item.run}
                  className={`w-full flex items-center gap-3 px-4 py-2.5 text-left text-[13px] transition-colors ${
                    active ? 'bg-primary-container/50 text-on-surface' : 'text-on-surface-variant hover:bg-surface-container-low'
                  }`}
                >
                  <Icon size={16} className={active ? 'text-primary' : 'text-on-surface-variant'} />
                  <span className="flex-1 font-medium text-on-surface">{item.label}</span>
                  <span className="text-[11px] text-on-surface-variant">{item.group}</span>
                </button>
              )
            })
          )}
        </div>
      </div>
    </div>
  )
}
