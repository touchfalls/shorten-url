import { useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource/instrument-serif/latin-400.css'
import '@fontsource/instrument-serif/latin-400-italic.css'
import '@fontsource-variable/montserrat'
import './styles.css'

const adminPath = '/_curlz/admin'
const recentLinksKey = 'curly_recent_links_v1'
const dateFormat = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })
const countFormat = new Intl.NumberFormat('ru')

const errorMessages = {
  'invalid url': 'Введите корректный адрес сайта, например example.com.',
  'restricted url host': 'Ссылки на IP-адреса, локальные и анонимные сети (.onion, .i2p) сокращать нельзя.',
  'invalid short': 'Используйте до 64 латинских букв, цифр, дефисов или подчёркиваний.',
  'invalid expiry': 'Укажите целое число часов в допустимом диапазоне.',
  'URL custom short is already in use': 'Это короткое имя уже занято. Выберите другое.',
  "you can't hack system": 'Вставьте ссылку на другой сайт. Адрес curly уже короткий.',
}

function requestError(data) {
  if (data?.error === 'Rate limit exceeded') {
    const minutes = Math.max(1, Number(data.rate_limit_reset) || 0)
    return `Лимит исчерпан. Попробуйте через ${minutes} мин. или отключите ненужную ссылку ниже.`
  }
  return errorMessages[data?.error] ?? 'Не удалось создать ссылку. Попробуйте ещё раз.'
}

function loadRecentLinks() {
  try {
    const raw = window.localStorage.getItem(recentLinksKey)
    const parsed = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed.slice(0, 15) : []
  } catch {
    return []
  }
}

function saveRecentLinks(items) {
  try {
    if (items.length === 0) {
      window.localStorage.removeItem(recentLinksKey)
    } else {
      window.localStorage.setItem(recentLinksKey, JSON.stringify(items.slice(0, 15)))
    }
  } catch {
    // Ignore storage restrictions in private browsing mode.
  }
}

export function App({ config = {}, nav, page }) {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState(null)
  const [recent, setRecent] = useState(loadRecentLinks)
  const [error, setError] = useState('')
  const [copyStatus, setCopyStatus] = useState('')
  const [busyId, setBusyId] = useState(0)
  const [rowNotice, setRowNotice] = useState(null)
  const resultLink = useRef(null)
  const rulesDialog = useRef(null)
  const privacyDialog = useRef(null)

  const contactEmail = config.contact_email

  function updateRecent(updater) {
    setRecent((current) => {
      const next = updater(current)
      saveRecentLinks(next)
      return next
    })
  }

  async function shorten(event) {
    event.preventDefault()
    if (busy) return

    const fields = new FormData(event.currentTarget)
    const url = fields.get('url').trim()
    const short = fields.get('short').trim()
    const expiryHours = fields.get('expiry') ? Number(fields.get('expiry')) : 24
    setResult(null)
    setCopyStatus('')
    setError('')
    if (!url) {
      setError(errorMessages['invalid url'])
      return
    }

    setBusy(true)
    try {
      const response = await fetch('/api/v1', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url, short, expiry: expiryHours }),
      })
      const data = await response.json().catch(() => null)
      if (!response.ok || typeof data?.short !== 'string') {
        setError(requestError(data))
        return
      }
      const fullShort = `${window.location.protocol}//${data.short}`
      const item = {
        id: data.id || 0,
        short: fullShort,
        url: data.url || url,
        expiresAt: new Date(Date.now() + (Number(data.expiry) || expiryHours) * 3600 * 1000).toISOString(),
        manageToken: data.manage_token || '',
        disabled: false,
      }
      setResult(item)
      if (item.id && item.manageToken) {
        updateRecent((current) => [item, ...current.filter((entry) => entry.id !== item.id)])
      }
    } catch {
      setError('Не удалось связаться с сервером. Проверьте соединение и попробуйте ещё раз.')
    } finally {
      setBusy(false)
    }
  }

  async function copyText(text, onFallback) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      if (onFallback) onFallback()
      return false
    }
  }

  async function copyResult() {
    if (!result) return
    const ok = await copyText(result.short, () => {
      const link = resultLink.current
      if (!link) return
      link.focus()
      const range = document.createRange()
      range.selectNodeContents(link)
      const selection = window.getSelection()
      selection?.removeAllRanges()
      selection?.addRange(range)
    })
    setCopyStatus(ok ? 'Скопировано' : 'Ссылка выделена. Скопируйте её вручную.')
  }

  async function copyRecent(item) {
    const ok = await copyText(item.short)
    setRowNotice({ id: item.id, message: ok ? 'Скопировано' : 'Не удалось скопировать. Скопируйте адрес вручную.' })
  }

  async function disableLink(item) {
    if (!item.id || !item.manageToken || busyId) return
    setBusyId(item.id)
    setError('')
    try {
      const response = await fetch(`/api/v1/links/${item.id}/disable`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: item.manageToken }),
      })
      if (!response.ok) throw new Error('Could not disable link')
      const body = await response.json().catch(() => null)
      const remaining = typeof body?.rate_limit === 'number'
        ? ` · доступно в лимите: ${countFormat.format(body.rate_limit)}`
        : ''
      updateRecent((current) => current.map((entry) => entry.id === item.id ? { ...entry, disabled: true, manageToken: '' } : entry))
      setResult((current) => current?.id === item.id ? { ...current, disabled: true, manageToken: '' } : current)
      setRowNotice({ id: item.id, message: `Ссылка отключена${remaining}` })
      if (result?.id === item.id) {
        setCopyStatus(`Ссылка отключена${remaining}`)
      }
    } catch {
      setRowNotice({ id: item.id, message: 'Ссылка уже истекла или была отключена.' })
    } finally {
      setBusyId(0)
    }
  }

  function clearRecent() {
    updateRecent(() => [])
    setRowNotice(null)
  }

  return (
    <div className="shell">
      {nav}
      {page ?? <main className="workspace">
        <div className="intro">
          <h1 className="wordmark">cur<em>ly</em></h1>
          <p>Анонимный сокращатель ссылок</p>
        </div>

        <form onSubmit={shorten} aria-busy={busy}>
          <label htmlFor="url" className="sr-only">Длинная ссылка</label>
          <div className="submit-line">
            <input id="url" name="url" type="text" inputMode="url" autoComplete="url"
              autoCapitalize="none" spellCheck={false} placeholder="Вставьте длинную ссылку" required />
            <button type="submit" className="primary" disabled={busy}>
              {busy ? 'Сокращаем…' : 'Сократить'}
            </button>
          </div>
          {error && <p className="error" role="alert">{error}</p>}

          <details>
            <summary>Дополнительные настройки</summary>
            <div className="options">
              <div>
                <label htmlFor="short">Короткое имя</label>
                <input id="short" name="short" autoCapitalize="none" spellCheck={false}
                  maxLength={64} pattern="(?:[A-Za-z0-9_]|-)+" title="Латинские буквы, цифры, дефис и подчёркивание"
                  placeholder="my-link" />
              </div>
              <div>
                <label htmlFor="expiry">Срок, часы</label>
                <input id="expiry" name="expiry" type="number" min="1" max="2562047" step="1" defaultValue="24" />
              </div>
            </div>
          </details>
        </form>

        <div aria-live="polite">
          {result && (
            <section className="result" aria-label="Результат">
              <p className="result-label" id="result-label">Короткая ссылка</p>
              <div className="result-line">
                {result.disabled
                  ? <strong>{result.short}</strong>
                  : <a ref={resultLink} href={result.short} aria-describedby="result-label">{result.short}</a>}
                <div className="result-actions">
                  {!result.disabled && (
                    <button type="button" className="copy" onClick={copyResult}>
                      {copyStatus === 'Скопировано' ? copyStatus : 'Копировать'}
                    </button>
                  )}
                  {!result.disabled && result.manageToken && (
                    <button
                      type="button"
                      className="text-button"
                      disabled={busyId === result.id}
                      onClick={() => disableLink(result)}
                    >
                      {busyId === result.id ? 'Отключаем…' : 'Отключить'}
                    </button>
                  )}
                </div>
              </div>
              {copyStatus && copyStatus !== 'Скопировано' && <p className="copy-feedback">{copyStatus}</p>}
            </section>
          )}
        </div>

        {config.self_disable && recent.length > 0 && (
          <section className="recent-links" aria-label="Ссылки, созданные в этом браузере">
            <div className="dashboard-heading">
              <h2>Недавние ссылки в этом браузере</h2>
              <button type="button" className="text-button" onClick={clearRecent}>Очистить</button>
            </div>
            <ul className="link-history">
              {recent.map((item) => {
                const expired = new Date(item.expiresAt) <= new Date()
                const active = !item.disabled && !expired
                return (
                  <li key={item.id}>
                    <div>
                      {active ? <a href={item.short}>{item.short}</a> : <strong>{item.short}</strong>}
                      <p className="link-target">{item.url}</p>
                      <p className="link-date">
                        {item.disabled
                          ? 'Отключена вами'
                          : <>{active ? 'Действует до ' : 'Истекла '}<time dateTime={item.expiresAt}>{dateFormat.format(new Date(item.expiresAt))}</time></>}
                      </p>
                      {active && (
                        <div className="link-actions">
                          <button type="button" className="text-button" onClick={() => copyRecent(item)}>Копировать</button>
                          {item.manageToken && (
                            <button
                              type="button"
                              className="text-button"
                              disabled={busyId === item.id}
                              onClick={() => disableLink(item)}
                            >
                              {busyId === item.id ? 'Отключаем…' : 'Отключить'}
                            </button>
                          )}
                        </div>
                      )}
                      {rowNotice?.id === item.id && <p role="status" className="copy-feedback">{rowNotice.message}</p>}
                    </div>
                  </li>
                )
              })}
            </ul>
          </section>
        )}
      </main>}

      <footer className="footer">
        <div className="footer-meta">
          <span>{config.operator_name ? `Владелец: ${config.operator_name}` : 'curly'}</span>
          {contactEmail && (
            <a href={`mailto:${contactEmail}?subject=${encodeURIComponent('Обращение / жалоба на ссылку curly')}`}>
              Жалобы и обращения: {contactEmail}
            </a>
          )}
        </div>
        <div className="footer-links">
          <button type="button" className="text-button" aria-haspopup="dialog" onClick={() => rulesDialog.current?.showModal()}>
            Правила сервиса
          </button>
          <button type="button" className="text-button" aria-haspopup="dialog" onClick={() => privacyDialog.current?.showModal()}>
            Приватность
          </button>
        </div>
      </footer>

      <dialog ref={rulesDialog} className="rules-dialog" aria-labelledby="rules-title">
        <div className="dialog-heading">
          <h2 id="rules-title">Правила сервиса</h2>
          <form method="dialog">
            <button type="submit" className="text-button">Закрыть</button>
          </form>
        </div>
        <dl>
          <dt>Какие ссылки можно сократить</dt>
          <dd>Подходят публичные адреса HTTP и HTTPS с доменным именем. Сокращение ссылок на сырые IP-адреса, локальные узлы и анонимные сети (<code>.onion</code>, <code>.i2p</code>) запрещено.</dd>
          <dt>Сколько действует ссылка и досрочное отключение</dt>
          <dd>По умолчанию 24 часа. Срок можно изменить перед созданием, а недавнюю одноразовую ссылку можно отключить досрочно из того же браузера — короткое имя сразу освободится, а лимит создания пополнится на 1 слот.</dd>
          <dt>Конфиденциальные данные</dt>
          <dd>Любой, у кого есть короткий адрес, может открыть его. Не сокращайте ссылки, содержащие пароли, токены или персональные данные.</dd>
          <dt>Запрещённое использование и модерация</dt>
          <dd>Запрещено использовать curly для распространения информации, запрещённой законодательством РФ, спама, фишинга, вредоносного ПО, нарушения авторских прав и мошенничества. Нарушающие ссылки отключаются модератором без предупреждения.</dd>
          <dt>Жалобы и юридически значимые сообщения (ст. 10 № 149-ФЗ)</dt>
          <dd>
            {contactEmail
              ? <>Сообщить о вредоносной или незаконной короткой ссылке либо направить обращение владельцу сайта можно по адресу <a href={`mailto:${contactEmail}`}>{contactEmail}</a>. Обращения о нарушении закона рассматриваются в срок до 24 часов.</>
              : 'Контактный адрес электронной почты владельца сайта задаётся в настройках сервера (CURLY_CONTACT_EMAIL).'}
          </dd>
        </dl>
      </dialog>

      <dialog ref={privacyDialog} className="rules-dialog" aria-labelledby="privacy-title">
        <div className="dialog-heading">
          <h2 id="privacy-title">Приватность и данные</h2>
          <form method="dialog">
            <button type="submit" className="text-button">Закрыть</button>
          </form>
        </div>
        <dl>
          <dt>Работа без регистрации и сбора персональных данных</dt>
          <dd>Сервис curly работает анонимно: регистрация не требуется, сайт не запрашивает и не хранит email, имена, телефоны или учётные записи пользователей.</dd>
          <dt>Отсутствие пользовательских cookie и сторонней аналитики</dt>
          <dd>Для посетителей сайт не устанавливает файлы cookie и не подключает рекламные, аналитические или зарубежные шрифтовые скрипты. IP-адреса посетителей не записываются в базу данных и журналы приложения (для защиты от спама используется только временный хэш в оперативной памяти со случайной солью).</dd>
          <dt>Что хранится на сервере и в вашем браузере</dt>
          <dd>На сервере хранятся только сокращённый адрес, целевой URL, срок действия, счётчик переходов и криптографический хэш одноразового ключа отключения. Список «Недавние ссылки» сохраняется исключительно локально в <code>localStorage</code> вашего браузера и может быть очищен одной кнопкой.</dd>
          <dt>Обращения по электронной почте</dt>
          <dd>
            {contactEmail
              ? <>Если вы добровольно направляете жалобу или обращение на адрес <a href={`mailto:${contactEmail}`}>{contactEmail}</a>, данные вашего письма используются исключительно для рассмотрения обращения и ответа на него.</>
              : 'При направлении добровольного обращения владельцу сайта данные письма используются исключительно для ответа на обращение.'}
          </dd>
        </dl>
      </dialog>
    </div>
  )
}

const root = createRoot(document.getElementById('root'))

async function start() {
  try {
    const response = await fetch('/_curlz/config')
    if (!response.ok) throw new Error('Configuration request failed')
    const config = await response.json()
    const pathname = window.location.pathname.replace(/\/+$/, '') || '/'
    if (pathname === adminPath) {
      const { AdminSite } = await import('./admin.jsx')
      root.render(<AdminSite config={config} Site={App} />)
      return
    }
    root.render(<App config={config} />)
  } catch {
    root.render(
      <main className="shell startup-error">
        <p role="alert">Не удалось загрузить настройки curly.</p>
        <button type="button" className="primary" onClick={() => window.location.reload()}>Повторить</button>
      </main>
    )
  }
}

start()
