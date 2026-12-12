import { useEffect, useState } from 'react'
import { ClerkProvider, UserButton, useAuth, useClerk } from '@clerk/react'
import { ruRU } from '@clerk/localizations'

const dashboardPath = '/_curlz/links'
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
                      {link.active ? 'Действует до ' : 'Истекла '}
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

function AccountApp({ Site }) {
  const { getToken, isSignedIn, isLoaded, userId } = useAuth()
  const { openSignIn, openSignUp } = useClerk()
  const atDashboard = window.location.pathname === dashboardPath
  const returnTo = atDashboard ? dashboardPath : '/'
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
      {atDashboard && <a className="account-home" href="/">curly</a>}
      {isLoaded && (isSignedIn ? (
        <div className="account-actions">
          <a href={atDashboard ? '/' : dashboardPath}>{atDashboard ? 'Сократить ссылку' : 'Мои ссылки'}</a>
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
