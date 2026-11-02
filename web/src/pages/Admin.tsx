import { useEffect, useState } from 'react'
import { api, errorText, formatBytes, type User } from '../api'

const GiB = 1024 ** 3

export function Users({ me }: { me: User }) {
  const [users, setUsers] = useState<User[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    api<User[]>('GET', '/admin/users').then(setUsers, (e) => setError(errorText(e)))
  }, [])

  async function update(u: User, patch: Partial<Pick<User, 'disabled' | 'quotaBytes'>>) {
    try {
      const next = await api<User>('PATCH', `/admin/users/${u.id}`, patch)
      setUsers((list) => list.map((x) => (x.id === next.id ? next : x)))
      setError('')
    } catch (e) {
      setError(errorText(e))
    }
  }

  return (
    <section>
      <h2>Kullanıcılar</h2>
      <p className="muted">Kota mantıksal bir limittir; toplam kotalar havuzdaki gerçek boş alanı aşabilir.</p>
      {error && <p role="alert">{error}</p>}
      <table>
        <thead>
          <tr>
            <th>Kullanıcı</th>
            <th>Kullanım</th>
            <th>Kota (GiB)</th>
            <th>Durum</th>
          </tr>
        </thead>
        <tbody>
          {users.map((u) => (
            <tr key={u.id}>
              <td>
                {u.username} {u.role === 'OWNER' && <small>(owner)</small>}
              </td>
              <td>{formatBytes(u.usedBytes)}</td>
              <td>
                <input
                  type="number"
                  min={0}
                  step="any"
                  defaultValue={+(u.quotaBytes / GiB).toFixed(2)}
                  aria-label={`${u.username} kotası (GiB)`}
                  onBlur={(e) => {
                    const bytes = Math.round(Number(e.currentTarget.value) * GiB)
                    if (bytes !== u.quotaBytes) void update(u, { quotaBytes: bytes })
                  }}
                />
              </td>
              <td>
                {u.id === me.id ? (
                  'aktif'
                ) : (
                  <label>
                    <input type="checkbox" checked={!u.disabled} onChange={(e) => update(u, { disabled: !e.target.checked })} />{' '}
                    {u.disabled ? 'devre dışı' : 'aktif'}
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

export function Settings() {
  const [open, setOpen] = useState<boolean | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    api<{ registrationOpen: boolean }>('GET', '/admin/settings').then(
      (s) => setOpen(s.registrationOpen),
      (e) => setError(errorText(e)),
    )
  }, [])

  async function toggle(next: boolean) {
    try {
      const s = await api<{ registrationOpen: boolean }>('PATCH', '/admin/settings', { registrationOpen: next })
      setOpen(s.registrationOpen)
    } catch (e) {
      setError(errorText(e))
    }
  }

  return (
    <section>
      <h2>Ayarlar</h2>
      {error && <p role="alert">{error}</p>}
      {open !== null && (
        <label>
          <input type="checkbox" checked={open} onChange={(e) => toggle(e.target.checked)} /> Yeni kullanıcı kaydına izin ver
        </label>
      )}
    </section>
  )
}
