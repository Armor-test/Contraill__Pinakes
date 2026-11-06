import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes, type User } from '../api'
import { languages, useI18n, type Lang } from '../i18n'
import { Bar, Icon, toneFor } from '../ui'

const GiB = 1024 ** 3

export function Users({ me }: { me: User }) {
  const { t } = useI18n()
  const [users, setUsers] = useState<User[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    api<User[]>('GET', '/admin/users').then(setUsers, (e) => setError(errorText(e, t)))
  }, [t])

  async function update(u: User, patch: Partial<Pick<User, 'disabled' | 'quotaBytes'>>) {
    try {
      const next = await api<User>('PATCH', `/admin/users/${u.id}`, patch)
      setUsers((list) => list.map((x) => (x.id === next.id ? next : x)))
      setError('')
    } catch (e) {
      setError(errorText(e, t))
    }
  }

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.users')}</h1>
          <p>{t('users.sub')}</p>
        </div>
      </div>
      {error && <p role="alert">{error}</p>}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('users.user')}</th>
              <th>{t('users.status')}</th>
              <th style={{ minWidth: 180 }}>{t('users.usage')}</th>
              <th className="num">{t('users.quota')}</th>
            </tr>
          </thead>
          <tbody>
            {users.map((u) => {
              const pct = u.quotaBytes ? (u.usedBytes / u.quotaBytes) * 100 : 0
              return (
                <tr key={u.id}>
                  <td>
                    <div className="name-cell">
                      <span className="avatar" aria-hidden="true">{u.username.slice(0, 2)}</span>
                      <span>{u.username}</span>
                      {u.role === 'OWNER' && <span className="pill">{t('users.owner')}</span>}
                    </div>
                  </td>
                  <td>
                    {u.id === me.id ? (
                      <span className="pill ok">{t('users.active')}</span>
                    ) : (
                      <label className="check">
                        <input
                          type="checkbox"
                          checked={!u.disabled}
                          onChange={(e) => update(u, { disabled: !e.target.checked })}
                          aria-label={t('users.enabledFor', { name: u.username })}
                        />
                        <span className={`pill ${u.disabled ? 'danger' : 'ok'}`}>{u.disabled ? t('users.disabled') : t('users.active')}</span>
                      </label>
                    )}
                  </td>
                  <td>
                    <Bar value={pct} tone={toneFor(pct) ?? 'ok'} />
                    <span className="mono muted" style={{ fontSize: 11.5 }}>{formatBytes(u.usedBytes)}</span>
                  </td>
                  <td className="num">
                    <input
                      type="number"
                      min={0}
                      step="any"
                      defaultValue={+(u.quotaBytes / GiB).toFixed(2)}
                      aria-label={t('users.quotaFor', { name: u.username })}
                      onBlur={(e) => {
                        const bytes = Math.round(Number(e.currentTarget.value) * GiB)
                        if (bytes !== u.quotaBytes) void update(u, { quotaBytes: bytes })
                      }}
                    />
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <p className="muted" style={{ margin: 0, fontSize: 12.5 }}>{t('users.note')}</p>
    </>
  )
}

export function Settings({ me }: { me: User }) {
  const { t, lang, setLang } = useI18n()
  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.settings')}</h1>
          <p>{t('settings.sub')}</p>
        </div>
      </div>
      <section className="card">
        <label className="field" style={{ maxWidth: 260 }}>
          {t('settings.language')}
          <select value={lang} onChange={(e) => setLang(e.target.value as Lang)}>
            {Object.entries(languages).map(([code, name]) => (
              <option key={code} value={code}>{name}</option>
            ))}
          </select>
        </label>
      </section>
      {me.role === 'OWNER' && <InstanceSettings />}
      {me.role === 'OWNER' && <RecoveryExport />}
    </>
  )
}

function InstanceSettings() {
  const { t } = useI18n()
  const [open, setOpen] = useState<boolean | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    api<{ registrationOpen: boolean }>('GET', '/admin/settings').then((s) => setOpen(s.registrationOpen), (e) => setError(errorText(e, t)))
  }, [t])

  async function toggle(next: boolean) {
    try {
      setOpen((await api<{ registrationOpen: boolean }>('PATCH', '/admin/settings', { registrationOpen: next })).registrationOpen)
    } catch (e) {
      setError(errorText(e, t))
    }
  }

  return (
    <section className="card">
      <div className="card-head"><h2>{t('settings.instance')}</h2></div>
      {error && <p role="alert">{error}</p>}
      {open !== null && (
        <label className="check">
          <input type="checkbox" checked={open} onChange={(e) => toggle(e.target.checked)} />
          {t('settings.registration')}
        </label>
      )}
    </section>
  )
}

function RecoveryExport() {
  const { t } = useI18n()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function download(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = e.currentTarget
    setBusy(true)
    setError('')
    try {
      const bundle = await api<object>('POST', '/admin/recovery-export', { password: new FormData(form).get('password') })
      const url = URL.createObjectURL(new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json' }))
      const a = Object.assign(document.createElement('a'), { href: url, download: `pinakes-recovery-${new Date().toISOString().slice(0, 10)}.json` })
      a.click()
      URL.revokeObjectURL(url)
      form.reset()
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="card">
      <div className="card-head"><h2>{t('settings.recovery')}</h2></div>
      <p className="muted" style={{ marginTop: 0, maxWidth: '70ch' }}>{t('settings.recoveryNote')}</p>
      <form className="row" onSubmit={download} style={{ maxWidth: 520 }}>
        <input name="password" type="password" required autoComplete="current-password" placeholder={t('settings.recoveryPassword')} aria-label={t('settings.recoveryPassword')} />
        <button className="btn" disabled={busy}><Icon name="download" />{t('settings.recoveryDownload')}</button>
      </form>
      {error && <p role="alert" style={{ marginTop: 10 }}>{error}</p>}
    </section>
  )
}
