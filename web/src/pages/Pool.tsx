import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes, type DriveAccount } from '../api'
import { useI18n, type Key } from '../i18n'
import { Bar, Cells, Icon, toneFor } from '../ui'

const statusTone = { ACTIVE: 'ok', FULL: 'warn', THROTTLED: 'warn', AUTH_REQUIRED: 'danger', DISABLED: undefined } as const

export function StatusPill({ status }: { status: DriveAccount['status'] }) {
  const { t } = useI18n()
  return <span className={`pill ${statusTone[status] ?? ''}`}>{t(`status.${status}` as Key)}</span>
}

export function DriveSummary({ d }: { d: DriveAccount }) {
  const limit = d.quotaLimit
  return (
    <div className="drive-head">
      <strong title={d.email}>{d.email}</strong>
      <span className="mono muted" style={{ fontSize: 12 }}>{limit ? `${Math.round((d.quotaUsage / limit) * 100)}%` : formatBytes(d.storedBytes)}</span>
      <StatusPill status={d.status} />
    </div>
  )
}

async function connect(setError: (s: string) => void, t: (k: Key) => string) {
  try {
    const { url } = await api<{ url: string }>('POST', '/admin/drives/connect')
    location.href = url
  } catch (e) {
    setError(errorText(e, t))
  }
}

function Vault({ d, onChange }: { d: DriveAccount; onChange: () => void }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [shown, setShown] = useState<{ email: string; password: string; note: string } | null>(null)
  const [error, setError] = useState('')
  const path = `/admin/drives/${d.id}/credentials`
  const run = async (fn: () => Promise<void>) => {
    try {
      setError('')
      await fn()
    } catch (e) {
      setError(errorText(e, t))
    }
  }
  const save = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget))
    void run(async () => {
      await api('PUT', path, f)
      setShown(null)
      onChange()
    })
  }
  const reveal = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const password = new FormData(e.currentTarget).get('password')
    void run(async () => setShown(await api('POST', `${path}/reveal`, { password })))
  }

  if (!open) {
    return (
      <button className="btn ghost" onClick={() => setOpen(true)}>
        {t('pool.signin')} {d.hasCredentials && <span className="dot ok" />}
      </button>
    )
  }
  return (
    <div className="vault">
      <p className="muted">{t('pool.signinNote')}</p>
      {d.hasCredentials && !shown && (
        <form className="row" onSubmit={reveal}>
          <input name="password" type="password" required autoComplete="current-password" placeholder={t('pool.signinOwnerPassword')} aria-label={t('pool.signinOwnerPassword')} />
          <button className="btn">{t('pool.signinReveal')}</button>
        </form>
      )}
      {(!d.hasCredentials || shown) && (
        <form className="vault-form" onSubmit={save}>
          <input name="email" defaultValue={shown?.email ?? d.email} placeholder={t('pool.signinEmail')} aria-label={t('pool.signinEmail')} autoComplete="off" />
          <input name="password" type={shown ? 'text' : 'password'} defaultValue={shown?.password} placeholder={t('pool.signinPassword')} aria-label={t('pool.signinPassword')} autoComplete="off" spellCheck={false} />
          <input name="note" defaultValue={shown?.note} placeholder={t('pool.signinNoteField')} aria-label={t('pool.signinNoteField')} />
          <div className="row">
            <button className="btn">{t('pool.signinSave')}</button>
            {d.hasCredentials && (
              <button type="button" className="btn ghost danger" onClick={() => run(async () => { await api('DELETE', path); setShown(null); onChange() })}>
                {t('pool.signinDelete')}
              </button>
            )}
          </div>
        </form>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  )
}

function DriveCard({ d, onChange, onError }: { d: DriveAccount; onChange: () => void; onError: (s: string) => void }) {
  const { t } = useI18n()
  const limit = d.quotaLimit
  const pinakes = limit ? d.storedBytes / limit : 0
  const reserved = limit ? d.reservedBytes / limit : 0
  const foreign = limit ? Math.max(0, d.quotaUsage - d.storedBytes) / limit : 0
  const totalPct = limit ? (d.quotaUsage / limit) * 100 : 0
  const act = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
      onChange()
    } catch (e) {
      onError(errorText(e, t))
    }
  }

  return (
    <article className={`drive ${d.status === 'AUTH_REQUIRED' ? 'bad' : ''}`}>
      <div className="drive-head">
        <strong title={d.email}>{d.email}</strong>
        <StatusPill status={d.status} />
      </div>
      <Cells pinakes={pinakes} reserved={reserved} foreign={foreign} />
      <div>
        <Bar label={t('pool.pinakes')} value={pinakes * 100} tone="ok" />
        <Bar label={t('pool.total')} value={totalPct} tone={toneFor(totalPct)} />
      </div>
      <div className="meta">
        <span>{t('pool.objects', { n: String(d.objects) })} · {formatBytes(d.storedBytes)}</span>
        <span>{limit ? formatBytes(limit) : t('pool.unlimited')}</span>
      </div>
      <div className="drive-actions">
        <Vault d={d} onChange={onChange} />
        <div className="drive-actions push">
          {d.status === 'AUTH_REQUIRED' ? (
            <button className="btn primary" onClick={() => connect(onError, t)}>{t('pool.reconnect')}</button>
          ) : (
            <button className="btn ghost" onClick={() => act(() => api('PATCH', `/admin/drives/${d.id}`, { disabled: d.status !== 'DISABLED' }))}>
              {d.status === 'DISABLED' ? t('pool.resume') : t('pool.pause')}
            </button>
          )}
          <button
            className="btn ghost danger icon"
            disabled={d.objects > 0}
            title={d.objects > 0 ? t('pool.holdsData') : t('pool.disconnect', { email: d.email })}
            aria-label={t('pool.disconnect', { email: d.email })}
            onClick={() => confirm(t('pool.disconnectConfirm', { email: d.email })) && act(() => api('DELETE', `/admin/drives/${d.id}`))}
          >
            <Icon name="x" />
          </button>
        </div>
      </div>
    </article>
  )
}

export function Pool() {
  const { t } = useI18n()
  const [drives, setDrives] = useState<DriveAccount[] | null>(null)
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  // ?drive=connected|denied|failed is set by the OAuth callback redirect.
  const [result] = useState(() => new URLSearchParams(location.search).get('drive'))

  useEffect(() => {
    if (result) history.replaceState(null, '', location.pathname + location.hash)
  }, [result])

  useEffect(() => {
    api<DriveAccount[]>('GET', '/admin/drives').then(setDrives, (e) => setError(errorText(e, t)))
  }, [t, version])

  const needsTunnel = location.protocol === 'http:' && location.hostname !== 'localhost' && location.hostname !== '127.0.0.1'

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.pool')}</h1>
          <p>{t('pool.sub')}</p>
        </div>
        <div className="actions">
          <button className="btn primary" onClick={() => connect(setError, t)}>
            <Icon name="plus" />
            {t('pool.connect')}
          </button>
        </div>
      </div>
      {result === 'connected' && <p className="notice ok" role="status">{t('pool.connected')}</p>}
      {result === 'denied' && <p className="notice">{t('pool.denied')}</p>}
      {result === 'failed' && <p role="alert">{t('pool.failed')}</p>}
      {needsTunnel && <p className="notice">{t('pool.localhost')}</p>}
      {error && <p role="alert">{error}</p>}
      {drives && drives.length === 0 && <div className="card empty">{t('pool.empty')}</div>}
      {drives && drives.length > 0 && (
        <section className="card">
          <div className="drives">
            {drives.map((d) => (
              <DriveCard key={d.id} d={d} onChange={() => setVersion((v) => v + 1)} onError={setError} />
            ))}
          </div>
          <div className="legend">
            <span><i style={{ background: 'var(--ok-cell)' }} />{t('pool.legendPinakes')}</span>
            <span><i style={{ background: 'var(--warn)' }} />{t('pool.legendReserved')}</span>
            <span><i style={{ background: 'var(--foreign)' }} />{t('pool.legendForeign')}</span>
            <span><i style={{ background: 'var(--cell-empty)' }} />{t('pool.legendFree')}</span>
          </div>
        </section>
      )}
    </>
  )
}
