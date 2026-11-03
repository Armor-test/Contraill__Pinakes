import { useState, type FormEvent } from 'react'
import { api, errorText, type User } from '../api'
import { useI18n } from '../i18n'

type Mode = 'setup' | 'login' | 'register'

export function AuthForm({
  mode,
  onDone,
  onSwitch,
}: {
  mode: Mode
  onDone: (u: User) => void
  onSwitch?: () => void
}) {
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
      const path = mode === 'setup' ? '/setup' : `/auth/${mode}`
      onDone(await api<User>('POST', path, f))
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
          <label>
            {t('auth.setupToken')}
            <input name="setupToken" required autoComplete="off" />
          </label>
        </>
      )}
      <label>
        {t('auth.username')}
        <input name="username" required autoComplete="username" />
      </label>
      <label>
        {t('auth.password')}
        <input
          name="password"
          type="password"
          required
          minLength={mode === 'login' ? undefined : 10}
          autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      <button disabled={busy}>{title}</button>
      {onSwitch && (
        <button type="button" className="link" onClick={onSwitch}>
          {mode === 'login' ? t('auth.toRegister') : t('auth.toLogin')}
        </button>
      )}
    </form>
  )
}
