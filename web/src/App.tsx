import { useEffect, useState } from 'react'
import { api, ApiError, errorText, type Instance, type User } from './api'
import { AuthForm } from './pages/AuthForm'
import { Files } from './pages/Files'
import { Settings, Users } from './pages/Admin'

type Tab = 'files' | 'users' | 'settings'

export default function App() {
  const [instance, setInstance] = useState<Instance | null>(null)
  const [me, setMe] = useState<User | null>(null)
  const [authMode, setAuthMode] = useState<'login' | 'register'>('login')
  const [tab, setTab] = useState<Tab>('files')
  const [error, setError] = useState('')

  useEffect(() => {
    Promise.all([
      api<Instance>('GET', '/instance'),
      api<User>('GET', '/auth/me').catch((e) => {
        if (e instanceof ApiError && e.status === 401) return null
        throw e
      }),
    ]).then(([inst, user]) => {
      setInstance(inst)
      setMe(user)
    }, (e) => setError(errorText(e)))
  }, [])

  async function logout() {
    await api('POST', '/auth/logout')
    setMe(null)
    setTab('files')
  }

  if (error) return <main><p role="alert">{error}</p></main>
  if (!instance) return <main><p>Yükleniyor…</p></main>

  if (!me) {
    const mode = instance.setupRequired ? 'setup' : authMode
    return (
      <main className="narrow">
        <h1>Pinakes</h1>
        <AuthForm
          key={mode}
          mode={mode}
          onDone={(u) => {
            setInstance({ ...instance, setupRequired: false })
            setMe(u)
          }}
          onSwitch={
            mode === 'setup' || (!instance.registrationOpen && mode === 'login')
              ? undefined
              : () => setAuthMode(mode === 'login' ? 'register' : 'login')
          }
        />
      </main>
    )
  }

  const tabs: [Tab, string][] = [['files', 'Dosyalar']]
  if (me.role === 'OWNER') tabs.push(['users', 'Kullanıcılar'], ['settings', 'Ayarlar'])

  return (
    <main>
      <header>
        <h1>Pinakes</h1>
        <nav aria-label="Bölümler">
          {tabs.map(([id, label]) => (
            <button key={id} className={tab === id ? 'active' : ''} aria-current={tab === id} onClick={() => setTab(id)}>
              {label}
            </button>
          ))}
        </nav>
        <span className="user">
          {me.username} <button className="link" onClick={logout}>Çıkış</button>
        </span>
      </header>
      {tab === 'files' && <Files me={me} />}
      {tab === 'users' && <Users me={me} />}
      {tab === 'settings' && <Settings />}
    </main>
  )
}
