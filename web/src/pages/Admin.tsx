import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes, unlimited, type AuditEvent, type Instance, type User } from '../api'
import { languages, useI18n, type Lang } from '../i18n'
import { Bar, Icon, toneFor } from '../ui'

const GiB = 1024 ** 3

export function Users({ me }: { me: User }) {
  const { t } = useI18n()
  const [users, setUsers] = useState<User[]>([])
  const [error, setError] = useState('')
  const [temp, setTemp] = useState<{ name: string; password: string } | null>(null)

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

  async function reset(u: User) {
    if (!confirm(t('users.resetConfirm', { name: u.username }))) return
    try {
      const r = await api<{ temporaryPassword: string }>('POST', `/admin/users/${u.id}/reset-password`)
      setTemp({ name: u.username, password: r.temporaryPassword })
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
      {temp && (
        <p className="notice ok" role="status">
          {t('users.resetDone', { name: temp.name })} <strong className="mono">{temp.password}</strong>
        </p>
      )}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('users.user')}</th>
              <th>{t('users.status')}</th>
              <th style={{ minWidth: 180 }}>{t('users.usage')}</th>
              <th className="num">{t('users.quota')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {users.map((u) => {
              const pct = u.quotaBytes > 0 ? (u.usedBytes / u.quotaBytes) * 100 : 0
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
                    <div className="row" style={{ justifyContent: 'flex-end', flexWrap: 'nowrap' }}>
                      <label className="check" style={{ fontSize: 12.5 }}>
                        <input
                          type="checkbox"
                          checked={unlimited(u.quotaBytes)}
                          onChange={(e) => update(u, { quotaBytes: e.target.checked ? -1 : 5 * GiB })}
                          aria-label={t('users.unlimitedFor', { name: u.username })}
                        />
                        {t('unlimited')}
                      </label>
                      {!unlimited(u.quotaBytes) && (
                        <input
                          key={u.quotaBytes}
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
                      )}
                    </div>
                  </td>
                  <td>
                    {u.id !== me.id && (
                      <button className="btn ghost" onClick={() => reset(u)} aria-label={t('users.reset', { name: u.username })}>
                        {t('users.resetShort')}
                      </button>
                    )}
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

export function Settings({ me, onInstanceChange, shareBase }: { me: User; onInstanceChange: (p: Partial<Instance>) => void; shareBase: string }) {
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
      <ChangePassword />
      <Sessions />
      {me.role === 'OWNER' && <InstanceSettings onInstanceChange={onInstanceChange} shareBase={shareBase} />}
      {me.role === 'OWNER' && <RecoveryExport />}
      {me.role === 'OWNER' && <AuditLog />}
    </>
  )
}

type InstanceFlags = { registrationOpen: boolean; publicSharing: boolean; credentialVault: boolean }

function InstanceSettings({ onInstanceChange, shareBase }: { onInstanceChange: (p: Partial<Instance>) => void; shareBase: string }) {
  const { t } = useI18n()
  const [st, setSt] = useState<InstanceFlags | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    api<InstanceFlags>('GET', '/admin/settings').then(setSt, (e) => setError(errorText(e, t)))
  }, [t])

  // Optimistic: the checkbox flips immediately and reverts if saving fails.
  async function change(patch: Partial<InstanceFlags>) {
    const prev = st
    setSt((s) => (s ? { ...s, ...patch } : s))
    try {
      const next = await api<InstanceFlags>('PATCH', '/admin/settings', patch)
      setSt(next)
      onInstanceChange(next)
      setError('')
    } catch (e) {
      setSt(prev)
      setError(errorText(e, t))
    }
  }

  return (
    <>
      <section className="card">
        <div className="card-head"><h2>{t('settings.instance')}</h2></div>
        {error && <p role="alert">{error}</p>}
        {st && (
          <label className="check">
            <input type="checkbox" checked={st.registrationOpen} onChange={(e) => change({ registrationOpen: e.target.checked })} />
            {t('settings.registration')}
          </label>
        )}
      </section>
      <section className="card">
        <div className="card-head"><h2>{t('settings.sharing')}</h2></div>
        {st && (
          <label className="check">
            <input type="checkbox" checked={st.publicSharing} onChange={(e) => change({ publicSharing: e.target.checked })} />
            {t('settings.sharingToggle')}
          </label>
        )}
        <p className="muted" style={{ margin: '10px 0 0', maxWidth: '70ch', fontSize: 12.5 }}>
          {t('settings.sharingNote', { base: shareBase || location.origin })}
        </p>
      </section>
      <section className="card">
        <div className="card-head"><h2>{t('settings.vault')}</h2></div>
        {st && (
          <label className="check">
            <input type="checkbox" checked={st.credentialVault} onChange={(e) => change({ credentialVault: e.target.checked })} />
            {t('settings.vaultToggle')}
          </label>
        )}
        <p className="muted" style={{ margin: '10px 0 0', maxWidth: '70ch', fontSize: 12.5 }}>{t('settings.vaultNote')}</p>
      </section>
    </>
  )
}

function AuditLog() {
  const { t, lang } = useI18n()
  const [events, setEvents] = useState<AuditEvent[] | null>(null)
  useEffect(() => {
    api<AuditEvent[]>('GET', '/admin/audit').then(setEvents, () => setEvents([]))
  }, [])
  const date = new Intl.DateTimeFormat(lang, { dateStyle: 'short', timeStyle: 'medium' })
  return (
    <section className="card">
      <div className="card-head"><h2>{t('settings.audit')}</h2></div>
      {events && events.length === 0 && <p className="muted">{t('settings.auditEmpty')}</p>}
      {events && events.length > 0 && (
        <div className="table-wrap" style={{ maxHeight: 360, overflowY: 'auto' }}>
          <table>
            <tbody>
              {events.map((e) => (
                <tr key={e.id}>
                  <td className="dim">{date.format(new Date(e.at))}</td>
                  <td><span className="pill">{e.action}</span></td>
                  <td>{e.actor}</td>
                  <td className="dim">{e.target}{e.detail ? ` · ${e.detail}` : ''}</td>
                  <td className="dim hide-sm">{e.ip}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

type SessionInfo = { id: string; createdAt?: string; userAgent?: string; ip?: string; current: boolean }

/** "Firefox on Linux" from a user-agent string; unknown parts fall back to the raw string. */
function device(ua = '') {
  const browser = [['Edg/', 'Edge'], ['Firefox/', 'Firefox'], ['Chrome/', 'Chrome'], ['Safari/', 'Safari']].find(([k]) => ua.includes(k))?.[1]
  const os = [['Android', 'Android'], ['iPhone', 'iOS'], ['iPad', 'iPadOS'], ['Windows', 'Windows'], ['Mac OS', 'macOS'], ['Linux', 'Linux']].find(([k]) => ua.includes(k))?.[1]
  return browser && os ? `${browser} · ${os}` : ua.slice(0, 60) || '—'
}

function Sessions() {
  const { t, lang } = useI18n()
  const [list, setList] = useState<SessionInfo[] | null>(null)
  const [version, setVersion] = useState(0)
  const [error, setError] = useState('')
  useEffect(() => {
    api<SessionInfo[]>('GET', '/auth/sessions').then(setList, (e) => setError(errorText(e, t)))
  }, [version, t])
  const act = (path: string) =>
    api('DELETE', path).then(() => setVersion((v) => v + 1), (e) => setError(errorText(e, t)))
  const date = new Intl.DateTimeFormat(lang, { dateStyle: 'short', timeStyle: 'short' })
  return (
    <section className="card">
      <div className="card-head">
        <h2>{t('settings.sessions')}</h2>
        {list && list.length > 1 && <button className="btn ghost" onClick={() => act('/auth/sessions')}>{t('settings.sessionsOthers')}</button>}
      </div>
      {error && <p role="alert">{error}</p>}
      <div className="table-wrap">
      <table>
        <tbody>
          {list?.map((s) => (
            <tr key={s.id}>
              <td>{device(s.userAgent)} {s.current && <span className="pill ok">{t('settings.sessionCurrent')}</span>}</td>
              <td className="mono muted">{s.ip}</td>
              <td className="mono muted">{s.createdAt ? date.format(new Date(s.createdAt)) : '—'}</td>
              <td style={{ textAlign: 'right' }}>
                {!s.current && <button className="btn ghost" onClick={() => act(`/auth/sessions/${s.id}`)}>{t('settings.sessionEnd')}</button>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      </div>
    </section>
  )
}

function ChangePassword() {
  const { t } = useI18n()
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = e.currentTarget
    const f = new FormData(form)
    if (f.get('newPassword') !== f.get('newPassword2')) {
      setMsg({ ok: false, text: t('settings.passwordMismatch') })
      return
    }
    try {
      await api('POST', '/auth/password', { currentPassword: f.get('currentPassword'), newPassword: f.get('newPassword') })
      form.reset()
      setMsg({ ok: true, text: t('settings.passwordChanged') })
    } catch (err) {
      setMsg({ ok: false, text: errorText(err, t) })
    }
  }

  return (
    <section className="card">
      <div className="card-head"><h2>{t('settings.password')}</h2></div>
      <form className="share-form" onSubmit={submit} style={{ maxWidth: 760 }}>
        <label className="field">{t('settings.currentPassword')}<input name="currentPassword" type="password" required autoComplete="current-password" /></label>
        <label className="field">{t('settings.newPassword')}<input name="newPassword" type="password" required minLength={6} autoComplete="new-password" /></label>
        <label className="field">{t('settings.newPassword2')}<input name="newPassword2" type="password" required minLength={6} autoComplete="new-password" /></label>
        <button className="btn">{t('settings.passwordSave')}</button>
      </form>
      {msg && <p className={msg.ok ? 'notice ok' : ''} role={msg.ok ? 'status' : 'alert'} style={{ marginTop: 10 }}>{msg.text}</p>}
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
      const f = new FormData(form)
      if (f.get('passphrase') !== f.get('passphrase2')) {
        setError(t('settings.recoveryMismatch'))
        return
      }
      await api('POST', '/auth/confirm', { password: f.get('password') })
      const bundle = await api<object>('POST', '/admin/recovery-export', { passphrase: f.get('passphrase') })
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
      <form className="share-form" onSubmit={download} style={{ maxWidth: 760 }}>
        <label className="field">{t('settings.recoveryPassword')}<input name="password" type="password" required autoComplete="current-password" /></label>
        <label className="field">{t('settings.recoveryPassphrase')}<input name="passphrase" type="password" required minLength={12} autoComplete="new-password" /></label>
        <label className="field">{t('settings.recoveryPassphrase2')}<input name="passphrase2" type="password" required minLength={12} autoComplete="new-password" /></label>
        <button className="btn" disabled={busy}><Icon name="download" />{t('settings.recoveryDownload')}</button>
      </form>
      {error && <p role="alert" style={{ marginTop: 10 }}>{error}</p>}
    </section>
  )
}
