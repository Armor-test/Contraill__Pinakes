import { useState, type FormEvent } from 'react'
import { api, errorText, type User } from '../api'
import { useI18n } from '../i18n'

type Mode = 'setup' | 'login' | 'register'

export function AuthForm({ mode, onDone, onSwitch }: { mode: Mode; onDone: (u: User) => void; onSwitch?: () => void }) {
  const { t } = useI18n()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const title = t(`auth.${mode}`)

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    setBusy(true)
    setError('')
    try {
      onDone(await api<User>('POST', mode === 'setup' ? '/setup' : `/auth/${mode}`, f))
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>{title}</h2>
      {mode === 'setup' && (
        <>
          <p className="muted">{t('auth.setupHint')}</p>
          <label className="field">
            {t('auth.setupToken')}
            <input name="setupToken" required autoComplete="off" />
          </label>
        </>
      )}
      <label className="field">
        {t('auth.username')}
        <input name="username" required autoComplete="username" />
      </label>
      <label className="field">
        {t('auth.password')}
        <input
          name="password"
          type="password"
          required
          minLength={mode === 'login' ? undefined : 6}
          autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      <button className="btn primary" disabled={busy}>{title}</button>
      {mode === 'login' && <p className="muted" style={{ margin: 0, fontSize: 12.5 }}>{t('auth.forgot')}</p>}
      {onSwitch && (
        <button type="button" className="link" onClick={onSwitch}>
          {mode === 'login' ? t('auth.toRegister') : t('auth.toLogin')}
        </button>
      )}
    </form>
  )
}
