import { useEffect, useMemo, useRef, useState, type ChangeEvent, type SyntheticEvent } from 'react'
import { flushSync } from 'react-dom'
import './App.css'

interface Item {
  type: 'link' | 'link_checked' | 'category'
  id: string
  name: string
  url?: string
  icon?: string
  description?: string
  health_url?: string
  health_match?: string
  match_icon?: string
  poll_interval?: number
  items?: Item[]
}

interface Category {
  id: string
  name: string
  icon?: string
  items?: Item[]
}

interface Config {
  title: string
  theme?: string
  poll_interval?: number
  root: Category
}

interface LinkStatus {
  healthy: boolean
  checked?: string
  on?: boolean
}

interface CertInfo {
  name: string
  subject: string
  not_after: string
}

type MdiMap = Record<string, string>

let cachedMdi: MdiMap | null = null
let mdiPromise: Promise<MdiMap> | null = null
let cachedCatalog: string[] | null = null

function loadMdi(): Promise<MdiMap> {
  if (cachedMdi) return Promise.resolve(cachedMdi)
  if (!mdiPromise) {
    mdiPromise = import('@mdi/js').then(mod => {
      cachedMdi = mod as unknown as MdiMap
      return cachedMdi
    })
  }
  return mdiPromise
}

function useMdiIcons(): MdiMap | null {
  const [icons, setIcons] = useState<MdiMap | null>(() => cachedMdi)
  useEffect(() => {
    if (icons) return
    let active = true
    loadMdi().then(loaded => {
      if (active) setIcons(loaded)
    }).catch(() => {})
    return () => { active = false }
  }, [icons])
  return icons
}

const mdiNameToSlug = (exportName: string) => exportName
  .slice(3)
  .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
  .replace(/([A-Z]+)([A-Z][a-z])/g, '$1-$2')
  .toLowerCase()

function getMdiCatalog(icons: MdiMap | null): string[] {
  if (!icons) return []
  if (cachedCatalog) return cachedCatalog
  const unique = new Set<string>()
  for (const name of Object.keys(icons)) {
    if (name.startsWith('mdi') && name.length > 3) {
      unique.add(mdiNameToSlug(name))
    }
  }
  cachedCatalog = Array.from(unique).sort()
  return cachedCatalog
}

function getMdiPath(icons: MdiMap | null, name?: string): string | null {
  if (!icons || !name?.startsWith('mdi:')) return null
  const iconSlug = name.slice(4)
  const exportName = 'mdi' + iconSlug.split('-').map(part => part.charAt(0).toUpperCase() + part.slice(1)).join('')
  return icons[exportName] || null
}

function Mdi({ icons, name, size = 1.25 }: { icons: MdiMap | null; name?: string; size?: number }) {
  const path = getMdiPath(icons, name)
  return path
    ? <svg viewBox="0 0 24 24" width={size * 24} height={size * 24} aria-hidden="true"><path fill="currentColor" d={path} /></svg>
    : null
}

function IconField({ label, help, value, onChange, icons, placeholder }: {
  label: string
  help?: string
  value: string
  onChange: (value: string) => void
  icons: MdiMap | null
  placeholder?: string
}) {
  const [typing, setTyping] = useState(false)
  const query = value.toLowerCase().trim().replace(/^mdi:/, '')
  const matches = useMemo(() => {
    if (!typing || !query) return []
    return getMdiCatalog(icons).filter(entry => entry.includes(query)).slice(0, 36)
  }, [icons, query, typing])

  return (
    <div className="icon-field">
      <label>
        {label}
        {help ? <span className="field-help">{help}</span> : null}
        <input
          value={value}
          placeholder={placeholder}
          onChange={event => { onChange(event.target.value); setTyping(true) }}
          onFocus={() => setTyping(false)}
          onBlur={() => setTyping(false)}
        />
      </label>
      {typing && query !== '' && (
        <div className="icon-options">
          {matches.map(match => (
            <button type="button" key={match} title={`mdi:${match}`} className={value === `mdi:${match}` ? 'selected' : ''} onMouseDown={event => event.preventDefault()} onClick={() => { onChange(`mdi:${match}`); setTyping(false) }}>
              <Mdi icons={icons} name={`mdi:${match}`} size={1.15} />
              <span>{match}</span>
            </button>
          ))}
          {matches.length === 0 && <span className="no-icons">No matching icons</span>}
        </div>
      )}
    </div>
  )
}

function findCategory(root: Category, id: string, trail: Category[] = []): { category: Category; trail: Category[] } | null {
  if (root.id === id) return { category: root, trail }
  for (const item of root.items || []) {
    if (item.type === 'category') {
      const child: Category = { id: item.id, name: item.name, icon: item.icon, items: item.items || [] }
      const found = findCategory(child, id, [...trail, root])
      if (found) return found
    }
  }
  return null
}

function collectSearch(items: Item[], categoryName: string, categoryId: string, out: { item: Item; categoryName: string; categoryId: string }[]) {
  for (const item of items) {
    out.push({ item, categoryName, categoryId })
    if (item.type === 'category') collectSearch(item.items || [], item.name, item.id, out)
  }
}

function CardIcon({ item, icons, status, relayOn }: { item: Item | Category; icons: MdiMap | null; status?: boolean; relayOn?: boolean }) {
  const iconName = relayOn === true && 'match_icon' in item && item.match_icon ? item.match_icon : item.icon
  const path = getMdiPath(icons, iconName)
  const statusClass = status === true ? ' healthy' : status === false ? ' unhealthy' : ''
  const statusLabel = status === true ? 'Healthy' : status === false ? 'Unhealthy' : undefined
  const relayLabel = relayOn === true ? 'On' : relayOn === false ? 'Off' : undefined

  return (
    <div className={`card-icon${statusClass}`} title={statusLabel}>
      {path
        ? <svg viewBox="0 0 24 24" width={1.45 * 24} height={1.45 * 24} aria-hidden="true"><path fill="currentColor" d={path} /></svg>
        : <span aria-hidden="true">{item.name.charAt(0).toUpperCase()}</span>}
      {statusLabel && <span className="sr-only">({statusLabel})</span>}
      {relayLabel && <span className="sr-only">({relayLabel})</span>}
    </div>
  )
}

function CardText({ item, subtitle }: { item: Item | Category; subtitle?: string }) {
  const url = 'url' in item ? item.url : undefined
  const description = 'description' in item ? item.description : undefined
  return (
    <div className="card-text">
      <strong>{item.name}</strong>
      <span>{description || subtitle || url || ('items' in item ? `${item.items?.length || 0} entries` : '')}</span>
    </div>
  )
}

function ItemDialog({
  type,
  item,
  defaultPollInterval,
  icons,
  onClose,
  onSave,
}: {
  type: 'link' | 'link_checked' | 'category'
  item?: Item
  defaultPollInterval: number
  icons: MdiMap | null
  onClose: () => void
  onSave: (item: Item) => void
}) {
  const [name, setName] = useState(item?.name || '')
  const [url, setUrl] = useState(item?.url || '')
  const [icon, setIcon] = useState(item?.icon || '')
  const [description, setDescription] = useState(item?.description || '')
  const [checked, setChecked] = useState(item?.type === 'link_checked')
  const [healthUrl, setHealthUrl] = useState(item?.health_url || '')
  const [healthMatch, setHealthMatch] = useState(item?.health_match || '')
  const [matchIcon, setMatchIcon] = useState(item?.match_icon || '')
  const [pollInterval, setPollInterval] = useState(item?.poll_interval ? String(item.poll_interval) : '')

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [onClose])

  const submit = (event: SyntheticEvent<HTMLFormElement>) => {
    event.preventDefault()
    const finalType = type === 'category' ? 'category' : checked ? 'link_checked' : 'link'
    const parsedPoll = pollInterval.trim() ? Math.max(1, Number.parseInt(pollInterval, 10) || defaultPollInterval) : undefined
    onSave({
      type: finalType,
      id: item?.id || '',
      name: name.trim(),
      url: type === 'category' ? undefined : url.trim(),
      icon: icon.trim() || undefined,
      description: type === 'category' ? undefined : description.trim() || undefined,
      health_url: finalType === 'link_checked' ? healthUrl.trim() || undefined : undefined,
      health_match: finalType === 'link_checked' ? healthMatch.trim() || undefined : undefined,
      match_icon: finalType === 'link_checked' && healthMatch.trim() ? matchIcon.trim() || undefined : undefined,
      poll_interval: finalType === 'link_checked' ? parsedPoll : undefined,
      items: type === 'category' ? item?.items || [] : undefined,
    })
  }

  return (
    <div className="dialog-backdrop" onMouseDown={event => event.target === event.currentTarget && onClose()}>
      <form className="dialog" onSubmit={submit}>
        <h2>{item ? 'Edit' : 'Add'} {type === 'category' ? 'category' : 'link'}</h2>
        <label>Name<input required value={name} onChange={event => setName(event.target.value)} /></label>
        {(type === 'link' || type === 'link_checked') && (
          <>
            <label>URL<input type="url" required value={url} onChange={event => setUrl(event.target.value)} placeholder="http://192.168.1.10" /></label>
            <label>Description<input value={description} onChange={event => setDescription(event.target.value)} /></label>
            <label className="checkbox-label"><input type="checkbox" checked={checked} onChange={event => setChecked(event.target.checked)} /> Checked link</label>
            {checked && (
              <>
                <label>Health URL <span className="field-help">Optional; defaults to URL</span><input type="url" value={healthUrl} onChange={event => setHealthUrl(event.target.value)} placeholder="http://192.168.1.10/health" /></label>
                <label>Health match <span className="field-help">Optional; regexp the response must match to show an on state</span><input value={healthMatch} onChange={event => setHealthMatch(event.target.value)} placeholder='"POWER"\s*:\s*"ON"' /></label>
                {healthMatch.trim() !== '' && (
                  <IconField label="Match icon" help="Optional; icon shown instead of the item icon when the match succeeds" value={matchIcon} onChange={setMatchIcon} icons={icons} placeholder="mdi:lightbulb" />
                )}
                <label>Poll interval (seconds) <span className="field-help">Optional; defaults to {defaultPollInterval}s</span><input type="number" min="1" value={pollInterval} onChange={event => setPollInterval(event.target.value)} placeholder={String(defaultPollInterval)} /></label>
              </>
            )}
          </>
        )}
        <IconField label="Icon" value={icon} onChange={setIcon} icons={icons} placeholder="mdi:router-network" />
        <div className="dialog-actions">
          <button type="button" className="secondary" onClick={onClose}>Cancel</button>
          <button type="submit">Save</button>
        </div>
      </form>
    </div>
  )
}

function SettingsDialog({
  config,
  onClose,
  onSave,
  onCertsChanged,
}: {
  config: Config
  onClose: () => void
  onSave: (updates: { title: string; poll_interval: number; rootName: string }) => void
  onCertsChanged: () => void
}) {
  const [title, setTitle] = useState(config.title)
  const [pollInterval, setPollInterval] = useState(String(config.poll_interval || 60))
  const [rootName, setRootName] = useState(config.root.name)
  const [certs, setCerts] = useState<CertInfo[]>([])
  const [certError, setCertError] = useState('')
  const [certBusy, setCertBusy] = useState(false)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [onClose])

  useEffect(() => {
    let active = true
    fetch('/api/certs')
      .then(response => response.ok ? response.json() : [])
      .then((data: CertInfo[]) => { if (active) setCerts(Array.isArray(data) ? data : []) })
      .catch(() => {})
    return () => { active = false }
  }, [])

  const uploadCert = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    setCertBusy(true)
    setCertError('')
    try {
      const response = await fetch(`/api/certs?name=${encodeURIComponent(file.name)}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-pem-file' },
        body: await file.text(),
      })
      const body = await readJSON(response)
      if (!response.ok) throw new Error(errorMessage(body, `Upload failed (HTTP ${response.status})`))
      setCerts(Array.isArray(body) ? body as CertInfo[] : [])
      onCertsChanged()
    } catch (err) {
      setCertError(err instanceof Error ? err.message : 'Upload failed')
    } finally {
      setCertBusy(false)
    }
  }

  const removeCert = async (name: string) => {
    if (!confirm(`Remove CA certificate “${name}”?`)) return
    setCertBusy(true)
    setCertError('')
    try {
      const response = await fetch(`/api/certs/${encodeURIComponent(name)}`, { method: 'DELETE' })
      const body = await readJSON(response)
      if (!response.ok) throw new Error(errorMessage(body, `Remove failed (HTTP ${response.status})`))
      setCerts(Array.isArray(body) ? body as CertInfo[] : [])
      onCertsChanged()
    } catch (err) {
      setCertError(err instanceof Error ? err.message : 'Remove failed')
    } finally {
      setCertBusy(false)
    }
  }

  const submit = (event: SyntheticEvent<HTMLFormElement>) => {
    event.preventDefault()
    onSave({
      title: title.trim(),
      poll_interval: Math.max(1, Number.parseInt(pollInterval, 10) || 60),
      rootName: rootName.trim(),
    })
  }

  return (
    <div className="dialog-backdrop" onMouseDown={event => event.target === event.currentTarget && onClose()}>
      <form className="dialog" onSubmit={submit}>
        <h2>Settings</h2>
        <label>Title<input required value={title} onChange={event => setTitle(event.target.value)} /></label>
        <label>Root breadcrumb label <span className="field-help">Shown in category breadcrumbs</span><input required value={rootName} onChange={event => setRootName(event.target.value)} /></label>
        <label>Default poll interval (seconds) <span className="field-help">Used by checked links without a custom interval</span><input type="number" min="1" required value={pollInterval} onChange={event => setPollInterval(event.target.value)} /></label>

        <div className="ca-section">
          <div className="ca-header">
            <div>
              <strong>Trusted CA certificates</strong>
              <p className="field-help">PEM .crt/.pem files trusted for HTTPS health checks</p>
            </div>
            <label className="ca-upload">
              {certBusy ? 'Uploading…' : 'Upload CA'}
              <input type="file" accept=".crt,.pem,.cer,application/x-x509-ca-cert,application/x-pem-file" disabled={certBusy} onChange={uploadCert} />
            </label>
          </div>
          {certs.length > 0 ? (
            <ul className="ca-list">
              {certs.map(cert => (
                <li key={cert.name}>
                  <div className="ca-info">
                    <strong>{cert.name}</strong>
                    <span>{cert.subject}{cert.not_after ? ` · Expires ${cert.not_after.slice(0, 10)}` : ''}</span>
                  </div>
                  <button type="button" className="ca-remove" disabled={certBusy} onClick={() => removeCert(cert.name)}>Remove</button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="field-help">No custom CA certificates loaded.</p>
          )}
          {certError && <p className="ca-error" role="alert">{certError}</p>}
        </div>

        <div className="dialog-actions">
          <button type="button" className="secondary" onClick={onClose}>Cancel</button>
          <button type="submit">Save</button>
        </div>
      </form>
    </div>
  )
}

async function readJSON(response: Response): Promise<unknown> {
  try {
    return await response.json()
  } catch {
    return {}
  }
}

function errorMessage(body: unknown, fallback: string): string {
  if (body && typeof body === 'object' && 'error' in body && typeof (body as { error: unknown }).error === 'string') {
    return (body as { error: string }).error
  }
  return fallback
}

function App() {
  const [config, setConfig] = useState<Config | null>(null)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [path, setPath] = useState(() => location.pathname.replace(/^\/+|\/+$/g, ''))
  const [dialog, setDialog] = useState<{ type: 'link' | 'link_checked' | 'category'; item?: Item; index?: number } | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [statuses, setStatuses] = useState<Record<string, LinkStatus>>({})
  const searchInputRef = useRef<HTMLInputElement>(null)
  const icons = useMdiIcons()

  const openSearch = () => {
    flushSync(() => setSearchOpen(true))
    searchInputRef.current?.focus()
  }

  const closeSearch = () => {
    setQuery('')
    setSearchOpen(false)
  }

  useEffect(() => {
    fetch('/api/config')
      .then(response => response.ok ? response.json() : Promise.reject(new Error(`HTTP ${response.status}`)))
      .then(setConfig)
      .catch(err => setError(err instanceof Error ? err.message : 'Failed to load configuration'))
  }, [])

  useEffect(() => {
    const theme = config?.theme || 'catppuccin-mocha'
    document.documentElement.dataset.theme = theme
  }, [config?.theme])

  useEffect(() => {
    if (config?.title) document.title = config.title
  }, [config?.title])

  useEffect(() => {
    const refreshStatus = () => {
      fetch('/api/status')
        .then(response => response.ok ? response.json() : {})
        .then(setStatuses)
        .catch(() => {})
    }
    refreshStatus()
    const timer = window.setInterval(refreshStatus, 5000)
    return () => window.clearInterval(timer)
  }, [])

  useEffect(() => {
    const handler = () => setPath(location.pathname.replace(/^\/+|\/+$/g, ''))
    window.addEventListener('popstate', handler)
    return () => window.removeEventListener('popstate', handler)
  }, [])

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (editing || dialog || settingsOpen) return
      if (event.key === '/' && !event.metaKey && !event.ctrlKey && !event.altKey) {
        const tag = (event.target as HTMLElement | null)?.tagName
        if (tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
          event.preventDefault()
          openSearch()
        }
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [editing, dialog, settingsOpen])

  const navigate = (id: string) => {
    const isRoot = !config || id === config.root.id
    history.pushState({}, '', isRoot ? '/' : '/' + id)
    setPath(isRoot ? '' : id)
    setQuery('')
    setSearchOpen(false)
  }

  const save = async (next: Config) => {
    const response = await fetch('/api/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(next),
    })
    const body = await readJSON(response)
    if (!response.ok) throw new Error(errorMessage(body, `Save failed (HTTP ${response.status})`))
    setError('')
    setConfig(body as Config)
  }

  const importYaml = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file) return
    try {
      const response = await fetch('/api/import', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-yaml' },
        body: await file.text(),
      })
      const body = await readJSON(response)
      if (!response.ok) throw new Error(errorMessage(body, `Import failed (HTTP ${response.status})`))
      setError('')
      setConfig(body as Config)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Import failed')
    }
  }

  const reloadFile = async () => {
    try {
      const response = await fetch('/api/reload', { method: 'POST' })
      const body = await readJSON(response)
      if (!response.ok) throw new Error(errorMessage(body, `Reload failed (HTTP ${response.status})`))
      setError('')
      setConfig(body as Config)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Reload failed')
    }
  }

  const searchResults = useMemo(() => {
    if (!config || !query.trim()) return []
    const out: { item: Item; categoryName: string; categoryId: string }[] = []
    collectSearch(config.root.items || [], config.root.name, config.root.id, out)
    const needle = query.toLowerCase()
    return out.filter(({ item, categoryName }) =>
      [item.name, item.description, item.url, categoryName].filter(Boolean).join(' ').toLowerCase().includes(needle)
    )
  }, [config, query])

  if (!config) return <main className="loading">{error || 'Loading…'}</main>

  const found = path ? findCategory(config.root, path) : null
  const current = found?.category || config.root
  const currentItems = current.items || []
  const trail = found?.trail || []
  const defaultPollInterval = config.poll_interval || 60

  const replaceItems = (items: Item[]): Config => {
    if (current.id === config.root.id) return { ...config, root: { ...config.root, items } }
    const replace = (cat: Category): Category => {
      if (cat.id === current.id) return { ...cat, items }
      return {
        ...cat,
        items: (cat.items || []).map(item =>
          item.type === 'category'
            ? { ...item, items: replace({ id: item.id, name: item.name, icon: item.icon, items: item.items || [] }).items }
            : item
        ),
      }
    }
    return { ...config, root: replace(config.root) }
  }

  const move = (index: number, delta: number) => {
    const items = [...currentItems]
    const target = index + delta
    if (target < 0 || target >= items.length) return
    ;[items[index], items[target]] = [items[target], items[index]]
    save(replaceItems(items)).catch(err => setError(err instanceof Error ? err.message : 'Save failed'))
  }

  const remove = (item: Item) => {
    if (!confirm(`Remove “${item.name}”?`)) return
    save(replaceItems(currentItems.filter(entry => entry.id !== item.id)))
      .catch(err => setError(err instanceof Error ? err.message : 'Save failed'))
  }

  const upsert = (draft: Item) => {
    const editIndex = dialog?.index
    const items = editIndex !== undefined
      ? currentItems.map((item, idx) => idx === editIndex ? draft : item)
      : [...currentItems, draft]
    save(replaceItems(items))
      .then(() => setDialog(null))
      .catch(err => setError(err instanceof Error ? err.message : 'Save failed'))
  }

  const healthStatus = (item: Item) => item.type === 'link_checked' ? statuses[item.id]?.healthy : undefined
  const relayState = (item: Item) => item.type === 'link_checked' ? statuses[item.id]?.on : undefined

  return (
    <div className={editing ? 'app editing' : 'app'}>
      <header className={searchOpen && !editing ? 'searching' : undefined}>
        <button className="brand" onClick={() => navigate(config.root.id)}>{config.title}</button>
        {editing ? (
          <div className="theme-controls">
            <label>Theme
              <select
                value={config.theme || 'catppuccin-mocha'}
                onChange={event => save({ ...config, theme: event.target.value }).catch(err => setError(err instanceof Error ? err.message : 'Save failed'))}
              >
                <option value="catppuccin-latte">Catppuccin Latte</option>
                <option value="catppuccin-frappe">Catppuccin Frappé</option>
                <option value="catppuccin-macchiato">Catppuccin Macchiato</option>
                <option value="catppuccin-mocha">Catppuccin Mocha</option>
              </select>
            </label>
            <button className="edit-button" onClick={() => setEditing(false)}>Done</button>
          </div>
        ) : (
          <div className="header-actions">
            {searchOpen ? (
              <div className="header-search">
                <svg className="search-icon" viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
                  <path fill="currentColor" d="M9.5 3A6.5 6.5 0 0 1 16 9.5c0 1.61-.59 3.09-1.56 4.23l.27.27h.79l5 5-1.5 1.5-5-5v-.79l-.27-.27A6.52 6.52 0 0 1 9.5 16 6.5 6.5 0 0 1 3 9.5 6.5 6.5 0 0 1 9.5 3m0 2C7 5 5 7 5 9.5S7 14 9.5 14 14 12 14 9.5 12 5 9.5 5" />
                </svg>
                <input
                  ref={searchInputRef}
                  type="search"
                  enterKeyHint="search"
                  aria-label="Search services"
                  value={query}
                  onChange={event => {
                    const next = event.target.value
                    setQuery(next)
                    if (next.trim()) window.scrollTo({ top: 0 })
                  }}
                  onKeyDown={event => {
                    if (event.key === 'Escape') closeSearch()
                  }}
                  onBlur={() => {
                    if (!query.trim()) setSearchOpen(false)
                  }}
                  placeholder="Find a service or address"
                />
                <button
                  type="button"
                  className="search-close"
                  aria-label="Close search"
                  onMouseDown={event => event.preventDefault()}
                  onClick={closeSearch}
                >×</button>
              </div>
            ) : (
              <button type="button" className="icon-button" aria-label="Search" title="Search (/)" onClick={openSearch}>
                <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
                  <path fill="currentColor" d="M9.5 3A6.5 6.5 0 0 1 16 9.5c0 1.61-.59 3.09-1.56 4.23l.27.27h.79l5 5-1.5 1.5-5-5v-.79l-.27-.27A6.52 6.52 0 0 1 9.5 16 6.5 6.5 0 0 1 3 9.5 6.5 6.5 0 0 1 9.5 3m0 2C7 5 5 7 5 9.5S7 14 9.5 14 14 12 14 9.5 12 5 9.5 5" />
                </svg>
              </button>
            )}
            <button type="button" className="icon-button edit-toggle" aria-label="Edit" title="Edit" onClick={() => { closeSearch(); setEditing(true) }}>
              <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
                <path fill="currentColor" d="M20.71 7.04c.39-.39.39-1.04 0-1.41l-2.34-2.34c-.37-.39-1.02-.39-1.41 0l-1.84 1.83 3.75 3.75M3 17.25V21h3.75L17.81 9.93l-3.75-3.75z" />
              </svg>
            </button>
          </div>
        )}
      </header>

      {editing && (
        <div className="edit-banner">
          <span>Editing</span>
          <div className="edit-banner-actions">
            <button type="button" onClick={() => setSettingsOpen(true)}>Settings</button>
            <a href="/api/export" download="index.yaml">Export YAML</a>
            <label className="import-label">
              Import YAML
              <input type="file" accept=".yaml,.yml,text/yaml" onChange={importYaml} />
            </label>
            <button type="button" onClick={reloadFile}>Reload file</button>
          </div>
        </div>
      )}

      <main>
        {query.trim() && !editing ? (
          <section>
            <div className="page-heading search-heading">
              <h1>{searchResults.length === 0 ? 'No matches' : `${searchResults.length} match${searchResults.length === 1 ? '' : 'es'}`}</h1>
            </div>
            <div className="grid">
              {searchResults.map(({ item, categoryName }) => item.type === 'link' || item.type === 'link_checked' ? (
                <a className="card card-link link-card" href={item.url} key={item.id}>
                  <CardIcon item={item} icons={icons} status={healthStatus(item)} relayOn={relayState(item)} />
                  <CardText item={item} subtitle={categoryName} />
                </a>
              ) : (
                <button className="card card-link category-card" onClick={() => navigate(item.id)} key={item.id}>
                  <CardIcon item={item} icons={icons} />
                  <CardText item={item} subtitle={categoryName} />
                </button>
              ))}
            </div>
          </section>
        ) : (
          <>
            {trail.length > 0 ? (
              <div className="page-heading">
                <nav className="breadcrumbs">
                  <button onClick={() => navigate(config.root.id)}>{config.root.name}</button>
                  {trail.filter(category => category.id !== config.root.id).map(category => (
                    <span key={category.id}> / <button onClick={() => navigate(category.id)}>{category.name}</button></span>
                  ))}
                </nav>
                <h1>{current.name}</h1>
              </div>
            ) : (
              <h1 className="sr-only">{config.title}</h1>
            )}

            {editing && (
              <div className="add-row">
                <button onClick={() => setDialog({ type: 'link' })}>+ Add link</button>
                <button className="secondary" onClick={() => setDialog({ type: 'category' })}>+ Add category</button>
              </div>
            )}

            {currentItems.length > 0 ? (
              <div className="grid">
                {currentItems.map((item, index) => (
                  <article className={item.type === 'category' ? 'card category-card' : 'card link-card'} key={item.id}>
                    {(item.type === 'link' || item.type === 'link_checked') && !editing ? (
                      <a className="card-main" href={item.url}>
                        <CardIcon item={item} icons={icons} status={healthStatus(item)} relayOn={relayState(item)} />
                        <CardText item={item} />
                      </a>
                    ) : (
                      <button
                        className="card-main"
                        onClick={() => item.type === 'category' ? navigate(item.id) : setDialog({ type: item.type, item, index })}
                      >
                        <CardIcon item={item} icons={icons} status={healthStatus(item)} relayOn={relayState(item)} />
                        <CardText item={item} />
                      </button>
                    )}
                    {editing && (
                      <div className="item-actions">
                        <button title="Move up" disabled={index === 0} onClick={() => move(index, -1)}>↑</button>
                        <button title="Move down" disabled={index === currentItems.length - 1} onClick={() => move(index, 1)}>↓</button>
                        <button onClick={() => setDialog({ type: item.type, item, index })}>Edit</button>
                        <button className="danger" onClick={() => remove(item)}>Remove</button>
                      </div>
                    )}
                  </article>
                ))}
              </div>
            ) : (
              <p className="empty-state">
                {editing ? 'No entries here yet. Add a link or category above.' : 'No entries yet. Click the pencil icon in the header to add links or categories.'}
              </p>
            )}
          </>
        )}

        {error && (
          <div className="error" role="alert">
            <span>{error}</span>
            <button type="button" className="error-dismiss" aria-label="Dismiss error" onClick={() => setError('')}>×</button>
          </div>
        )}
      </main>

      {dialog && (
        <ItemDialog
          type={dialog.type}
          item={dialog.item}
          defaultPollInterval={defaultPollInterval}
          icons={icons}
          onClose={() => setDialog(null)}
          onSave={upsert}
        />
      )}

      {settingsOpen && (
        <SettingsDialog
          config={config}
          onClose={() => setSettingsOpen(false)}
          onCertsChanged={() => {
            window.setTimeout(() => {
              fetch('/api/status')
                .then(response => response.ok ? response.json() : {})
                .then(setStatuses)
                .catch(() => {})
            }, 1500)
          }}
          onSave={({ title, poll_interval, rootName }) => {
            save({ ...config, title, poll_interval, root: { ...config.root, name: rootName } })
              .then(() => setSettingsOpen(false))
              .catch(err => setError(err instanceof Error ? err.message : 'Save failed'))
          }}
        />
      )}
    </div>
  )
}

export default App
