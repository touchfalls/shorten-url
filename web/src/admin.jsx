import { useEffect, useState } from 'react'

const statusFilters = [
  { value: '', label: 'Все' },
  { value: 'active', label: 'Активные' },
  { value: 'blocked', label: 'Отключённые' },
]
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })
const countFormat = new Intl.NumberFormat('ru')

function adminRequest(path, options = {}) {
  return fetch(path, { credentials: 'same-origin', ...options })
}

function Moderation({ onSessionExpired }) {
  const [data, setData] = useState(null)
  const [before, setBefore] = useState(0)
  const [status, setStatus] = useState('')
  const [queryInput, setQueryInput] = useState('')
  const [query, setQuery] = useState('')
  const [revision, setRevision] = useState(0)
  const [loading, setLoading] = useState(true)
  const [busyId, setBusyId] = useState(0)
  const [error, setError] = useState('')

  useEffect(() => {
    const trimmed = queryInput.trim()
    if (trimmed === query) return
    const timer = setTimeout(() => {
      setBefore(0)
      setQuery(trimmed)
    }, 200)
    return () => clearTimeout(timer)
  }, [queryInput, query])

  useEffect(() => {
    const controller = new AbortController()

    async function load() {
      setLoading(true)
      setError('')
      try {
        const params = new URLSearchParams()
        if (before) params.set('before', String(before))
        if (status) params.set('status', status)
        if (query) params.set('q', query)
        const suffix = params.toString()
        const response = await adminRequest(
          suffix ? `/api/v1/admin/links?${suffix}` : '/api/v1/admin/links',
          { signal: controller.signal },
        )
        if (controller.signal.aborted) return
        if (response.status === 401) {
          onSessionExpired()
          return
        }
        if (!response.ok) throw new Error('Could not load moderation links')
        const page = await response.json()
        if (!controller.signal.aborted) {
          setData((current) => before && current
            ? { ...page, links: [...current.links, ...page.links] }
            : page)
        }
      } catch {
        if (!controller.signal.aborted) setError('Не удалось загрузить ссылки. Попробуйте ещё раз.')
      } finally {
        if (!controller.signal.aborted) setLoading(false)
      }
    }

    load()
    return () => controller.abort()
  }, [before, status, query, revision, onSessionExpired])

  function refresh() {
    setBefore(0)
    setRevision((value) => value + 1)
  }

  function resetFilters() {
    setQueryInput('')
    setQuery('')
    setStatus('')
    setBefore(0)
  }

  async function moderate(link) {
    setBusyId(link.id)
    setError('')
    try {
      const action = link.blocked ? 'restore' : 'block'
      const response = await adminRequest(`/api/v1/admin/links/${link.id}/${action}`, { method: 'POST' })
      if (response.status === 401) {
        onSessionExpired()
        return
      }
      if (!response.ok) throw new Error('Could not moderate link')
      const nextBlocked = !link.blocked
      const nextActive = !nextBlocked && !link.disabled && new Date(link.expires_at) > new Date()
      const activeDelta = Number(nextActive) - Number(link.active)
      const blockedDelta = nextBlocked ? 1 : -1
      setData((current) => {
        if (!current) return current
        const updated = { ...link, blocked: nextBlocked, active: nextActive }
        const matchesStatus = !status || (status === 'active' ? nextActive : nextBlocked)
        return {
          ...current,
          active: Math.max(0, current.active + activeDelta),
          blocked: Math.max(0, (current.blocked ?? 0) + blockedDelta),
          links: matchesStatus
            ? current.links.map((item) => item.id === link.id ? updated : item)
            : current.links.filter((item) => item.id !== link.id),
        }
      })
    } catch {
      setError('Не удалось изменить состояние ссылки. Попробуйте ещё раз.')
    } finally {
      setBusyId(0)
    }
  }

  const hasFilters = Boolean(status || queryInput.trim())

  return (
    <main className="dashboard">
      <div className="dashboard-heading">
        <h1>Модерация ссылок</h1>
        <button type="button" className="text-button" onClick={refresh} disabled={loading}>
          Обновить
        </button>
      </div>
      {data && (
        <dl className="dashboard-totals" aria-label="Сводка модерации">
          <div><dt>Всего</dt><dd>{countFormat.format(data.total)}</dd></div>
          <div><dt>Активны</dt><dd>{countFormat.format(data.active)}</dd></div>
          <div><dt>Отключены</dt><dd>{countFormat.format(data.blocked ?? 0)}</dd></div>
        </dl>
      )}
      <div className="moderation-controls">
        <label htmlFor="moderation-search" className="sr-only">Поиск ссылок</label>
        <input
          id="moderation-search"
          type="search"
          value={queryInput}
          onChange={(event) => setQueryInput(event.target.value)}
          placeholder="Короткое имя или адрес назначения"
          autoCapitalize="none"
          spellCheck={false}
        />
        <div className="filter-pills" role="group" aria-label="Фильтр по состоянию">
          {statusFilters.map((item) => (
            <button
              key={item.value || 'all'}
              type="button"
              className="filter-pill"
              aria-pressed={status === item.value}
              onClick={() => { setStatus(item.value); setBefore(0) }}
            >
              {item.label}
            </button>
          ))}
          {hasFilters && (
            <button type="button" className="text-button inline-button" onClick={resetFilters}>
              Сбросить
            </button>
          )}
        </div>
      </div>
      {data && (
        <>
          {data.links.length === 0 ? (
            <p className="empty-links">{hasFilters ? 'По выбранному фильтру ссылок не найдено.' : 'Ссылок пока нет.'}</p>
          ) : (
            <ul className="link-history" aria-label="Все ссылки">
              {data.links.map((link) => (
                <li key={link.id}>
                  <div>
                    <strong>{window.location.origin}/{link.alias}</strong>
                    <p className="link-target">{link.url}</p>
                    <p className="link-date">
                      {link.blocked ? 'Отключена модератором' : link.disabled ? 'Отключена создателем' : link.active ? 'Активна' : 'Истекла'}
                      {!link.disabled && <> · до <time dateTime={link.expires_at}>{dateFormat.format(new Date(link.expires_at))}</time></>}
                    </p>
                    {(!link.disabled || link.blocked) && (
                      <button
                        type="button"
                        className="text-button"
                        disabled={busyId === link.id}
                        onClick={() => moderate(link)}
                      >
                        {busyId === link.id ? 'Сохраняем…' : link.blocked ? 'Восстановить' : 'Отключить'}
                      </button>
                    )}
                  </div>
                  <span className="link-count">Переходы <strong>{countFormat.format(link.clicks)}</strong></span>
                </li>
              ))}
            </ul>
          )}
          {data.next > 0 && !error && (
            <button type="button" className="copy" disabled={loading} onClick={() => setBefore(data.next)}>
              Показать ещё
            </button>
          )}
        </>
      )}
      {loading && <p role="status" className="dashboard-status">Загружаем…</p>}
      {error && (
        <div>
          <p role="alert" className="error">{error}</p>
          <button type="button" className="text-button" onClick={() => setRevision((value) => value + 1)}>Повторить</button>
        </div>
      )}
    </main>
  )
}

export function AdminSite({ config, Site }) {
  const [state, setState] = useState(config.admin_enabled ? 'checking' : 'disabled')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!config.admin_enabled) return
    let active = true
    adminRequest('/api/v1/admin/access')
      .then((response) => {
        if (!active) return
        if (response.ok) setState('allowed')
        else if (response.status === 403) setState('disabled')
        else setState('login')
      })
      .catch(() => {
        if (active) setState('login')
      })
    return () => { active = false }
  }, [config.admin_enabled])

  async function login(event) {
    event.preventDefault()
    if (busy || !password) return
    setBusy(true)
    setError('')
    try {
      const response = await adminRequest('/api/v1/admin/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ password }),
      })
      if (response.ok) {
        setPassword('')
        setState('allowed')
        return
      }
      const data = await response.json().catch(() => null)
      if (response.status === 429) setError('Слишком много попыток входа. Подождите 15 минут.')
      else if (response.status === 403) setState('disabled')
      else if (data?.error === 'invalid password') setError('Неверный пароль администратора.')
      else setError('Не удалось войти. Попробуйте ещё раз.')
    } catch {
      setError('Не удалось связаться с сервером.')
    } finally {
      setBusy(false)
    }
  }

  async function logout() {
    await adminRequest('/api/v1/admin/logout', { method: 'POST' }).catch(() => {})
    setState('login')
  }

  const nav = (
    <nav className="account-nav" aria-label="Панель модерации">
      <a className="account-home" href="/">curly</a>
      <div className="account-actions">
        <a href="/">Сократить ссылку</a>
        {state === 'allowed' && (
          <button className="text-button" type="button" onClick={logout}>Выйти</button>
        )}
      </div>
    </nav>
  )

  let page
  if (state === 'allowed') {
    page = <Moderation onSessionExpired={() => setState('login')} />
  } else if (state === 'disabled') {
    page = (
      <main className="dashboard">
        <h1>Модерация ссылок</h1>
        <p className="empty-links">Админ-панель отключена. Задайте <code>CURLY_ADMIN_PASSWORD</code> в настройках сервера и перезапустите сервис.</p>
      </main>
    )
  } else if (state === 'checking') {
    page = (
      <main className="dashboard">
        <h1>Модерация ссылок</h1>
        <p className="dashboard-status">Проверяем сессию…</p>
      </main>
    )
  } else {
    page = (
      <main className="dashboard">
        <h1>Панель модерации</h1>
        <p className="empty-links">Закрытый раздел для владельца сервиса.</p>
        <form className="admin-login" onSubmit={login} aria-busy={busy}>
          <label htmlFor="admin-password">Пароль администратора</label>
          <div className="submit-line">
            <input
              id="admin-password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="Введите пароль"
              required
            />
            <button type="submit" className="primary" disabled={busy}>
              {busy ? 'Входим…' : 'Войти'}
            </button>
          </div>
          {error && <p role="alert" className="error">{error}</p>}
        </form>
      </main>
    )
  }

  return <Site config={config} nav={nav} page={page} />
}
