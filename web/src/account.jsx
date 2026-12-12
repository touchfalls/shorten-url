import { useEffect, useState } from 'react'
import { ClerkProvider, UserButton, useAuth, useClerk } from '@clerk/react'
import { ruRU } from '@clerk/localizations'

const dashboardPath = '/_curlz/links'
const adminPath = '/_curlz/admin'
const statusFilters = [
  { value: '', label: 'Все' },
  { value: 'active', label: 'Активные' },
  { value: 'blocked', label: 'Отключённые' },
]
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })
const countFormat = new Intl.NumberFormat('ru')

async function authorizedRequest(getToken, path, options = {}) {
  const token = await getToken()
  if (!token) return new Response(null, { status: 401 })
  const headers = new Headers(options.headers)
  headers.set('Authorization', `Bearer ${token}`)
  return fetch(path, { ...options, headers })
}

function Dashboard({ getToken }) {
  const [data, setData] = useState(null)
  const [before, setBefore] = useState(0)
  const [revision, setRevision] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [copyStatus, setCopyStatus] = useState(null)

  async function copyLink(link) {
    try {
      await navigator.clipboard.writeText(`${window.location.origin}/${link.alias}`)
      setCopyStatus({ id: link.id, message: 'Скопировано' })
    } catch {
      setCopyStatus({ id: link.id, message: 'Не удалось скопировать. Выделите адрес и скопируйте вручную.' })
    }
  }

  useEffect(() => {
    const controller = new AbortController()

    async function load() {
      setLoading(true)
      setError('')
      try {
        const path = before ? `/api/v1/links?before=${before}` : '/api/v1/links'
        const response = await authorizedRequest(getToken, path, { signal: controller.signal })
        if (controller.signal.aborted) return
        if (response.status === 401) {
          setError('Сессия истекла. Войдите снова.')
          return
        }
        if (!response.ok) throw new Error('Could not load links')
        const page = await response.json()
        if (!controller.signal.aborted) {
          setData((current) => before && current
            ? { ...page, links: [...current.links, ...page.links] }
            : page)
        }
      } catch {
        if (!controller.signal.aborted) setError('Не удалось загрузить статистику. Попробуйте ещё раз.')
      } finally {
        if (!controller.signal.aborted) setLoading(false)
      }
    }

    load()
    return () => controller.abort()
  }, [getToken, before, revision])

  function refresh() {
    setBefore(0)
    setRevision((value) => value + 1)
  }

  return (
    <main className="dashboard">
      <div className="dashboard-heading">
        <h1>Мои ссылки</h1>
        {data && (
          <button type="button" className="text-button" onClick={refresh} disabled={loading}>
            Обновить
          </button>
        )}
      </div>
      {data && (
        <>
          <dl className="dashboard-totals" aria-label="Общая статистика">
            <div><dt>Создано</dt><dd>{countFormat.format(data.total)}</dd></div>
            <div><dt>Активны</dt><dd>{countFormat.format(data.active)}</dd></div>
            <div><dt>Переходы</dt><dd>{countFormat.format(data.clicks)}</dd></div>
          </dl>
          {data.links.length === 0 ? (
            <p className="empty-links">Здесь появятся созданные вами ссылки. <a href="/">Сократить ссылку</a></p>
          ) : (
            <ul className="link-history" aria-label="История ссылок">
              {data.links.map((link) => (
                <li key={link.id}>
                  <div>
                    {link.active
                      ? <a href={'/' + link.alias}>{window.location.origin}/{link.alias}</a>
                      : <strong>{window.location.origin}/{link.alias}</strong>}
                    <p className="link-target">{link.url}</p>
                    <p className="link-date">
                      {link.blocked ? 'Отключена · срок до ' : link.active ? 'Действует до ' : 'Истекла '}
                      <time dateTime={link.expires_at}>{dateFormat.format(new Date(link.expires_at))}</time>
                    </p>
                    {link.active && <button type="button" className="text-button" onClick={() => copyLink(link)} aria-label={`Копировать ссылку ${link.alias}`}>Копировать</button>}
                    {copyStatus?.id === link.id && <p role="status" className="copy-feedback">{copyStatus.message}</p>}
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
      {loading && <p role="status" className="dashboard-status">Загружаем статистику…</p>}
      {error && (
        <div>
          <p role="alert" className="error">{error}</p>
          <button type="button" className="text-button" onClick={() => setRevision((value) => value + 1)}>Повторить</button>
        </div>
      )}
    </main>
  )
}

function Moderation({ getToken }) {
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
        const response = await authorizedRequest(
          getToken,
          suffix ? `/api/v1/admin/links?${suffix}` : '/api/v1/admin/links',
          { signal: controller.signal },
        )
        if (controller.signal.aborted) return
        if (response.status === 401) {
          setError('Сессия истекла. Войдите снова.')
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
  }, [getToken, before, status, query, revision])

  function refresh() {
    setBefore(0)
    setRevision((value) => value + 1)
  }

  function filterByOwner(owner) {
    setQueryInput(owner)
    setQuery(owner)
    setBefore(0)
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
      const response = await authorizedRequest(getToken, `/api/v1/admin/links/${link.id}/${action}`, { method: 'POST' })
      if (response.status === 401) {
        setError('Сессия истекла. Войдите снова.')
        return
      }
      if (!response.ok) throw new Error('Could not moderate link')
      const nextBlocked = !link.blocked
      const nextActive = !nextBlocked && new Date(link.expires_at) > new Date()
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
          placeholder="Короткое имя, адрес назначения или владелец"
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
                      {link.blocked ? 'Отключена' : link.active ? 'Активна' : 'Истекла'} · до{' '}
                      <time dateTime={link.expires_at}>{dateFormat.format(new Date(link.expires_at))}</time>
                    </p>
                    <p className="link-date">
                      Владелец:{' '}
                      <button
                        type="button"
                        className="text-button inline-button"
                        onClick={() => filterByOwner(link.owner_id)}
                        title="Показать все ссылки этого владельца"
                      >
                        {link.owner_id}
                      </button>
                    </p>
                    <button
                      type="button"
                      className="text-button"
                      disabled={busyId === link.id}
                      onClick={() => moderate(link)}
                    >
                      {busyId === link.id ? 'Сохраняем…' : link.blocked ? 'Восстановить' : 'Отключить'}
                    </button>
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

function AccountApp({ Site }) {
  const { getToken, isSignedIn, isLoaded, userId } = useAuth()
  const { openSignIn, openSignUp } = useClerk()
  const pathname = window.location.pathname.replace(/\/+$/, '') || '/'
  const atDashboard = pathname === dashboardPath
  const atAdmin = pathname === adminPath
  const [adminState, setAdminState] = useState('checking')
  const returnTo = atDashboard ? dashboardPath : atAdmin ? adminPath : '/'
  useEffect(() => {
    if (!isSignedIn) {
      setAdminState('denied')
      return
    }
    let active = true
    setAdminState('checking')
    authorizedRequest(getToken, '/api/v1/admin/access')
      .then((response) => {
        if (active) setAdminState(response.ok ? 'allowed' : 'denied')
      })
      .catch(() => {
        if (active) setAdminState('denied')
      })
    return () => { active = false }
  }, [getToken, isSignedIn, userId])
  const isAdmin = isSignedIn && adminState === 'allowed'
  const signIn = () => openSignIn({
    fallbackRedirectUrl: returnTo,
    signUpFallbackRedirectUrl: returnTo,
  })
  const signUp = () => openSignUp({
    fallbackRedirectUrl: returnTo,
    signInFallbackRedirectUrl: returnTo,
  })

  const nav = (
    <nav className="account-nav" aria-label="Аккаунт">
      {(atDashboard || atAdmin) && <a className="account-home" href="/">curly</a>}
      {isLoaded && (isSignedIn ? (
        <div className="account-actions">
          <a href={atDashboard ? '/' : dashboardPath}>{atDashboard ? 'Сократить ссылку' : 'Мои ссылки'}</a>
          {isAdmin && <a href={atAdmin ? '/' : adminPath}>{atAdmin ? 'Сократить ссылку' : 'Модерация'}</a>}
          <UserButton />
        </div>
      ) : (
        <div className="account-actions">
          <button className="text-button" type="button" onClick={signUp}>Регистрация</button>
          <button className="text-button" type="button" onClick={signIn}>Войти по почте</button>
        </div>
      ))}
    </nav>
  )

  let dashboard
  if (atDashboard) {
    dashboard = isSignedIn
      ? <Dashboard key={userId} getToken={getToken} />
      : <main className="dashboard"><h1>Мои ссылки</h1><p>{isLoaded ? 'Войдите по почте, чтобы увидеть статистику.' : 'Проверяем сессию…'}</p></main>
  }
  if (atAdmin) {
    dashboard = isAdmin
      ? <Moderation key={userId} getToken={getToken} />
      : <main className="dashboard">
          <h1>Модерация ссылок</h1>
          <p>{!isLoaded || (isSignedIn && adminState === 'checking')
            ? 'Проверяем доступ…'
            : !isSignedIn
              ? 'Войдите по почте, чтобы продолжить.'
              : 'Нет доступа к панели модерации.'}</p>
        </main>
  }

  return <Site
    nav={nav}
    dashboard={dashboard}
    authLoading={!isLoaded}
    onSignIn={isLoaded && !isSignedIn ? signIn : undefined}
    send={(path, options) => authorizedRequest(getToken, path, options)}
  />
}

export function AccountSite({ publishableKey, Site }) {
  return (
    <ClerkProvider publishableKey={publishableKey} localization={ruRU} appearance={{
      variables: {
        colorPrimary: '#274c3c',
        colorText: '#202b25',
        fontFamily: "'Montserrat Variable', system-ui, sans-serif",
      },
    }}>
      <AccountApp Site={Site} />
    </ClerkProvider>
  )
}
