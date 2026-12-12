import { useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import './styles.css'

const errorMessages = {
  'invalid url': 'Введите адрес сайта, например example.com.',
  'invalid short': 'Используйте до 64 латинских букв, цифр, дефисов или подчёркиваний.',
  'invalid expiry': 'Укажите целое число часов в допустимом диапазоне.',
  'URL custom short is already in use': 'Это короткое имя уже занято. Выберите другое.',
  "you can't hack system": 'Вставьте ссылку на другой сайт. Адрес Curlz уже короткий.',
}

function requestError(status, data) {
  if (status === 401) return 'Обновите страницу, чтобы снова войти.'
  if (data?.error === 'Rate limit exceeded') {
    const minutes = Math.max(1, Number(data.rate_limit_reset) || 0)
    return `Лимит исчерпан. Попробуйте через ${minutes} мин.`
  }
  return errorMessages[data?.error] ?? 'Не удалось создать ссылку. Попробуйте ещё раз.'
}

function App() {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState('')
  const [error, setError] = useState('')
  const [copyStatus, setCopyStatus] = useState('')
  const resultLink = useRef(null)

  async function shorten(event) {
    event.preventDefault()
    if (busy) return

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
      const response = await fetch('/api/v1', {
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
      <header className="top"><span className="wordmark">Curlz<span>.</span></span></header>
      <main className="workspace">
        <div className="intro">
          <h1>Сократить<br />{' '}ссылку</h1>
          <p>Вставьте длинный адрес и получите короткую ссылку, которой удобно поделиться.</p>
        </div>
        <div className="panel">
          <form onSubmit={shorten} aria-busy={busy}>
            <label htmlFor="url">Длинная ссылка</label>
            <input id="url" name="url" type="text" inputMode="url" autoComplete="url"
              autoCapitalize="none" spellCheck={false} placeholder="https://example.com/…" required />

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

            <button type="submit" className="primary" disabled={busy}>
              {busy ? 'Сокращаем…' : 'Сократить'}
            </button>
            {error && <p className="error" role="alert">{error}</p>}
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
        </div>
      </main>
    </div>
  )
}

createRoot(document.getElementById('root')).render(<App />)
