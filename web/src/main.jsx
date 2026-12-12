import { useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource/instrument-serif/latin-400.css'
import '@fontsource/instrument-serif/latin-400-italic.css'
import '@fontsource-variable/montserrat'
import './styles.css'

const errorMessages = {
  'invalid url': 'Введите адрес сайта, например example.com.',
  'invalid short': 'Используйте до 64 латинских букв, цифр, дефисов или подчёркиваний.',
  'invalid expiry': 'Укажите целое число часов в допустимом диапазоне.',
  'URL custom short is already in use': 'Это короткое имя уже занято. Выберите другое.',
  "you can't hack system": 'Вставьте ссылку на другой сайт. Адрес curly уже короткий.',
}

function requestError(status, data) {
  if (status === 401) return 'Обновите страницу, чтобы снова войти.'
  if (data?.error === 'Rate limit exceeded') {
    const minutes = Math.max(1, Number(data.rate_limit_reset) || 0)
    return `Лимит исчерпан. Попробуйте через ${minutes} мин.`
  }
  return errorMessages[data?.error] ?? 'Не удалось создать ссылку. Попробуйте ещё раз.'
}

function App({ send = fetch, onSignIn, nav, dashboard, authLoading = false }) {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState('')
  const [error, setError] = useState('')
  const [copyStatus, setCopyStatus] = useState('')
  const resultLink = useRef(null)
  const rulesDialog = useRef(null)

  async function shorten(event) {
    event.preventDefault()
    if (busy || authLoading) return
    if (onSignIn) {
      onSignIn()
      return
    }

    const fields = new FormData(event.currentTarget)
    const url = fields.get('url').trim()
    const short = fields.get('short').trim()
    const expiry = fields.get('expiry')
    setResult('')
    setCopyStatus('')
    setError('')
    if (!url) {
      setError(errorMessages['invalid url'])
      return
    }

    setBusy(true)
    try {
      const response = await send('/api/v1', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url, short, expiry: expiry ? Number(expiry) : 24 }),
      })
      const data = await response.json().catch(() => null)
      if (!response.ok || typeof data?.short !== 'string') {
        setError(requestError(response.status, data))
        return
      }
      setResult(`${window.location.protocol}//${data.short}`)
    } catch {
      setError('Не удалось связаться с сервером. Проверьте соединение и попробуйте ещё раз.')
    } finally {
      setBusy(false)
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(result)
      setCopyStatus('Скопировано')
    } catch {
      const link = resultLink.current
      if (!link) return
      link.focus()
      const range = document.createRange()
      range.selectNodeContents(link)
      const selection = window.getSelection()
      selection?.removeAllRanges()
      selection?.addRange(range)
      setCopyStatus('Ссылка выделена. Скопируйте её вручную.')
    }
  }

  return (
    <div className="shell">
      {nav}
      {dashboard ?? <main className="workspace">
        <div className="intro">
          <h1 className="wordmark">cur<em>ly</em></h1>
          <p>Сокращатель ссылок</p>
        </div>

        <form onSubmit={shorten} aria-busy={busy}>
          <label htmlFor="url" className="sr-only">Длинная ссылка</label>
          <div className="submit-line">
            <input id="url" name="url" type="text" inputMode="url" autoComplete="url"
              autoCapitalize="none" spellCheck={false} placeholder="Вставьте длинную ссылку" required />
            <button type="submit" className="primary" disabled={busy || authLoading}>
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
                <a ref={resultLink} href={result} aria-describedby="result-label">{result}</a>
                <button type="button" className="copy" onClick={copy}>
                  {copyStatus === 'Скопировано' ? copyStatus : 'Копировать'}
                </button>
              </div>
              {copyStatus && copyStatus !== 'Скопировано' && <p className="copy-feedback">{copyStatus}</p>}
            </section>
          )}
        </div>
      </main>}

      <footer className="footer">
        <span>Автор <a href="https://github.com/touchfalls">touchfalls</a></span>
        <button type="button" className="text-button" aria-haspopup="dialog" onClick={() => rulesDialog.current.showModal()}>
          Правила сервиса
        </button>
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
          <dd>Подходят адреса HTTP и HTTPS. Если указываете своё короткое имя, оно должно быть свободным.</dd>
          <dt>Сколько действует ссылка</dt>
          <dd>По умолчанию 24 часа. Срок можно изменить перед созданием. После истечения срока ссылка перестанет открываться.</dd>
          <dt>Кто может открыть ссылку</dt>
          <dd>Любой, у кого есть короткий адрес. Не сокращайте ссылки, содержащие пароли, токены или другие конфиденциальные данные.</dd>
          {nav && <>
            <dt>Что хранится в кабинете</dt>
            <dd>В кабинете видны ваши ссылки и число переходов по ним. История сохраняется и после истечения срока ссылки.</dd>
          </>}
          <dt>Ограничения</dt>
          <dd>У сервиса есть лимит на создание ссылок. Если он исчерпан, форма подскажет, когда можно повторить попытку.</dd>
          <dt>Запрещённое использование</dt>
          <dd>Не используйте curly для спама, фишинга, распространения вредоносных программ или незаконного контента.</dd>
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
    const { publishable_key: publishableKey } = await response.json()
    if (!publishableKey) {
      root.render(<App />)
      return
    }
    const { AccountSite } = await import('./account.jsx')
    root.render(<AccountSite publishableKey={publishableKey} Site={App} />)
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
