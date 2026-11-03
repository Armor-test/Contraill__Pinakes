import { useEffect, useState } from 'react'
import { api, errorText, formatBytes, type User } from '../api'
import { languages, useI18n, type Lang } from '../i18n'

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
    <section>
      <h2>{t('users.title')}</h2>
      <p className="muted">{t('users.note')}</p>
      {error && <p role="alert">{error}</p>}
      <table>
        <thead>
          <tr>
            <th>{t('users.user')}</th>
            <th>{t('users.usage')}</th>
            <th>{t('users.quota')}</th>
            <th>{t('users.status')}</th>
          </tr>
        </thead>
        <tbody>
          {users.map((u) => (
            <tr key={u.id}>
              <td>
                {u.username} {u.role === 'OWNER' && <small>{t('users.owner')}</small>}
              </td>
              <td>{formatBytes(u.usedBytes)}</td>
              <td>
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
              <td>
                {u.id === me.id ? (
                  t('users.active')
                ) : (
                  <label>
                    <input type="checkbox" checked={!u.disabled} onChange={(e) => update(u, { disabled: !e.target.checked })} />{' '}
                    {u.disabled ? t('users.disabled') : t('users.active')}
                  </label>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}

export function Settings({ me }: { me: User }) {
  const { t, lang, setLang } = useI18n()
  return (
    <section>
      <h2>{t('settings.title')}</h2>
      <label>
        {t('settings.language')}
        <select value={lang} onChange={(e) => setLang(e.target.value as Lang)}>
          {Object.entries(languages).map(([code, name]) => (
            <option key={code} value={code}>
              {name}
            </option>
          ))}
        </select>
      </label>
      {me.role === 'OWNER' && <InstanceSettings />}
    </section>
  )
}

function InstanceSettings() {
  const { t } = useI18n()
  const [open, setOpen] = useState<boolean | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    api<{ registrationOpen: boolean }>('GET', '/admin/settings').then(
      (s) => setOpen(s.registrationOpen),
      (e) => setError(errorText(e, t)),
    )
  }, [t])

  async function toggle(next: boolean) {
    try {
      const s = await api<{ registrationOpen: boolean }>('PATCH', '/admin/settings', { registrationOpen: next })
      setOpen(s.registrationOpen)
    } catch (e) {
      setError(errorText(e, t))
    }
  }

  return (
    <>
      <h3>{t('settings.instance')}</h3>
      {error && <p role="alert">{error}</p>}
      {open !== null && (
        <label>
          <input type="checkbox" checked={open} onChange={(e) => toggle(e.target.checked)} /> {t('settings.registration')}
        </label>
      )}
    </>
  )
}
