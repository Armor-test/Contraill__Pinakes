import { useEffect, useState, type ReactNode } from 'react'
import { api, ApiError, errorText, type Instance, type User } from './api'
import { useI18n, type Key } from './i18n'
import { Icon, type IconName } from './ui'
import { AuthForm } from './pages/AuthForm'
import { Overview } from './pages/Overview'
import { Files } from './pages/Files'
import { Pool } from './pages/Pool'
import { Settings, Users } from './pages/Admin'
import { Shares } from './pages/Shares'
import { PublicShare } from './pages/PublicShare'
import { Notifications } from './pages/Notifications'

// Anonymous visitors of a share link get a standalone page, no session needed.
const publicSlug = location.pathname.match(/^\/s\/([A-Za-z0-9]+)$/)?.[1]

type Page = 'overview' | 'files' | 'shares' | 'pool' | 'users' | 'settings'
const pages: Page[] = ['overview', 'files', 'shares', 'pool', 'users', 'settings']
const ownerOnly: Page[] = ['pool', 'users']
const icons: Record<Page, IconName> = { overview: 'overview', files: 'files', shares: 'share', pool: 'pool', users: 'users', settings: 'settings' }

function pageFromHash(): Page {
  const p = location.hash.replace('#/', '') as Page
  return pages.includes(p) ? p : 'overview'
}

export default function App() {
  return publicSlug ? <PublicShare slug={publicSlug} /> : <Workspace />
}

function Workspace() {
  const { t } = useI18n()
  const [instance, setInstance] = useState<Instance | null>(null)
  const [me, setMe] = useState<User | null>(null)
  const [authMode, setAuthMode] = useState<'login' | 'register'>('login')
  const [page, setPage] = useState<Page>(pageFromHash)
  const [crumbs, setCrumbs] = useState<ReactNode>(null)
  const [error, setError] = useState<unknown>(null)

  useEffect(() => {
    const onHash = () => setPage(pageFromHash())
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])

  const refreshMe = () =>
    api<User>('GET', '/auth/me').then(setMe, (e) => {
      if (e instanceof ApiError && e.status === 401) setMe(null)
      else throw e
    })

  useEffect(() => {
    Promise.all([api<Instance>('GET', '/instance'), refreshMe()]).then(([inst]) => setInstance(inst), setError)
  }, [])

  async function logout() {
    await api('POST', '/auth/logout')
    setMe(null)
  }

  if (error)
    return (
      <div className="auth">
        <div className="auth-card">
          <p role="alert">{errorText(error, t)}</p>
          <button className="btn" onClick={() => location.reload()}>{t('retry')}</button>
        </div>
      </div>
    )
  if (!instance) return <div className="auth"><p className="muted">{t('loading')}</p></div>

  if (!me) {
    const mode = instance.firstRun ? 'first' : authMode
    return (
      <div className="auth">
        <div className="auth-card">
          <div className="brand"><img src="/icon.svg" alt="" />Pinakes</div>
          <AuthForm
            key={mode}
            mode={mode}
            onDone={(u) => {
              setInstance({ ...instance, firstRun: false })
              setMe(u)
            }}
            onSwitch={
              mode === 'first' || (!instance.registrationOpen && mode === 'login')
                ? undefined
                : () => setAuthMode(mode === 'login' ? 'register' : 'login')
            }
          />
        </div>
      </div>
    )
  }

  const isOwner = me.role === 'OWNER'
  const current = !isOwner && ownerOnly.includes(page) ? 'overview' : page
  const link = (p: Page) => (
    <a key={p} className="nav-link" href={`#/${p}`} aria-current={current === p ? 'page' : undefined}>
      <Icon name={icons[p]} />
      {t(`nav.${p}` as Key)}
    </a>
  )

  return (
    <div className="shell">
      <nav className="sidebar" aria-label="Main">
        <div className="brand"><img src="/icon.svg" alt="" />Pinakes</div>
        {link('overview')}
        <div className="nav-group">{t('nav.storage')}</div>
        {link('files')}
        {link('shares')}
        {isOwner && link('pool')}
        {isOwner && <div className="nav-group">{t('nav.admin')}</div>}
        {isOwner && link('users')}
        <div className="spacer" />
        {link('settings')}
      </nav>
      <div className="main">
        <header className="topbar">
          <div className="crumbs">{current === 'files' && crumbs ? crumbs : <span>{t(`nav.${current}` as Key)}</span>}</div>
          <div className="grow" />
          {isOwner && <Notifications />}
          <div className="user-chip">
            <span className="hide-sm">{me.username}</span>
            <span className="avatar" aria-hidden="true">{me.username.slice(0, 2)}</span>
            <button className="btn ghost icon" onClick={logout} aria-label={t('logout')} title={t('logout')}>
              <Icon name="logout" />
            </button>
          </div>
        </header>
        <main className="content">
          {current === 'overview' && <Overview me={me} />}
          {current === 'files' && <Files me={me} onChange={refreshMe} setCrumbs={setCrumbs} shareBase={instance.shareBaseUrl} sharing={instance.publicSharing} />}
          {current === 'shares' && <Shares base={instance.shareBaseUrl} enabled={instance.publicSharing} />}
          {current === 'pool' && <Pool />}
          {current === 'users' && <Users me={me} />}
          {current === 'settings' && <Settings me={me} onInstanceChange={(p) => setInstance({ ...instance, ...p })} shareBase={instance.shareBaseUrl} />}
        </main>
      </div>
    </div>
  )
}
