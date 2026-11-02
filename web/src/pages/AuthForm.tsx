import { useState, type FormEvent } from 'react'
import { api, errorText, type User } from '../api'

type Mode = 'setup' | 'login' | 'register'

const titles: Record<Mode, string> = { setup: 'İlk kurulum', login: 'Giriş', register: 'Kayıt ol' }

export function AuthForm({
  mode,
  onDone,
  onSwitch,
}: {
  mode: Mode
  onDone: (u: User) => void
  onSwitch?: () => void
}) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    setBusy(true)
    setError('')
    try {
      const path = mode === 'setup' ? '/setup' : `/auth/${mode}`
      onDone(await api<User>('POST', path, f))
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="card" onSubmit={submit}>
      <h2>{titles[mode]}</h2>
      {mode === 'setup' && (
        <>
          <p className="muted">Kurulum anahtarı sunucu loglarında yazar (setup_token).</p>
          <label>
            Kurulum anahtarı
            <input name="setupToken" required autoComplete="off" />
          </label>
        </>
      )}
      <label>
        Kullanıcı adı
        <input name="username" required autoComplete="username" />
      </label>
      <label>
        Parola
        <input
          name="password"
          type="password"
          required
          minLength={mode === 'login' ? undefined : 10}
          autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      <button disabled={busy}>{titles[mode]}</button>
      {onSwitch && (
        <button type="button" className="link" onClick={onSwitch}>
          {mode === 'login' ? 'Hesabın yok mu? Kayıt ol' : 'Girişe dön'}
        </button>
      )}
    </form>
  )
}
