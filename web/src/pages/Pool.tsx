import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes, type DriveAccount } from '../api'
import { useI18n, type Key } from '../i18n'
import { Bar, Cells, Icon, Stat, toneFor } from '../ui'

const statusTone = {
  HEALTHY: 'ok',
  AUTH_REQUIRED: 'danger',
  UNAVAILABLE: 'warn',
  RATE_LIMITED: 'warn',
  STORAGE_FULL: 'warn',
  DRAINING: 'info',
  DISABLED: undefined,
} as const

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

/** Starts Google consent; with driveId it reauthorizes that account (email preselected). */
async function connect(setError: (s: string) => void, t: (k: Key) => string, driveId?: string) {
  try {
    const { url } = await api<{ url: string }>('POST', '/admin/drives/connect', driveId ? { driveId } : {})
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

type Affected = { total: number; uploadsInProgress: number; files: { id: string; name: string; size: number; owner: string }[] }

/** Which files a disconnected or failing account affects. */
function AffectedFiles({ driveId, objects }: { driveId: string; objects: number }) {
  const { t } = useI18n()
  const [data, setData] = useState<Affected | null>(null)
  if (objects === 0) return null
  return (
    <details onToggle={(e) => (e.currentTarget as HTMLDetailsElement).open && !data && api<Affected>('GET', `/admin/drives/${driveId}/files`).then(setData)}>
      <summary className="link">{t('pool.affected')}</summary>
      {data && (
        <div className="affected">
          <p className="muted">{t('pool.affectedTotal', { n: String(data.total), u: String(data.uploadsInProgress) })}</p>
          <ul>
            {data.files.map((f) => (
              <li key={f.id}><span className="name">{f.name}</span> <span className="mono muted">{f.owner} · {formatBytes(f.size)}</span></li>
            ))}
          </ul>
        </div>
      )}
    </details>
  )
}

function DriveCard({ d, onChange, onError }: { d: DriveAccount; onChange: () => void; onError: (s: string) => void }) {
  const { t, lang } = useI18n()
  const fmt = new Intl.DateTimeFormat(lang, { dateStyle: 'short', timeStyle: 'short' })
  const when = (iso?: string) => (iso ? fmt.format(new Date(iso)) : t('pool.never'))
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
      <dl className="facts">
        {d.displayName && (<><dt>{t('pool.name')}</dt><dd>{d.displayName}</dd></>)}
        <dt>{t('pool.free')}</dt><dd className="mono">{limit ? formatBytes(Math.max(0, limit - d.quotaUsage)) : '—'}</dd>
        <dt>{t('pool.lastApi')}</dt><dd className="mono">{when(d.lastApiSuccessAt)}</dd>
        <dt>{t('pool.lastRefresh')}</dt><dd className="mono">{when(d.lastTokenRefreshAt)}</dd>
        {d.lastError && (<><dt>{t('pool.lastError')}</dt><dd className="mono">{t(`drivErr.${d.lastError}` as Key)} · {when(d.lastErrorAt)}</dd></>)}
      </dl>
      {d.status === 'AUTH_REQUIRED' && <p className="notice" role="alert">{t('pool.authHelp')}</p>}
      <AffectedFiles driveId={d.id} objects={d.objects} />
      <div className="drive-actions">
        <Vault d={d} onChange={onChange} />
        <div className="drive-actions push">
          {d.status === 'AUTH_REQUIRED' ? (
            <button className="btn primary" onClick={() => connect(onError, t, d.id)}>{t('pool.reconnect')}</button>
          ) : (
            <button className="btn ghost" onClick={() => act(() => api('PATCH', `/admin/drives/${d.id}`, { disabled: d.storage !== 'DISABLED' }))}>
              {d.storage === 'DISABLED' ? t('pool.resume') : t('pool.pause')}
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

type Usage = {
  since: string
  total: { calls: number; errors: number; retries: number; quotaUnits: number; bytesDownloaded: number; bytesUploaded: number }
  egressToday: number
  egressDailyLimit: number
}

/** Google API use: today's download volume against its cap, and call counts since start. */
function UsageCard() {
  const { t } = useI18n()
  const [u, setU] = useState<Usage | null>(null)
  useEffect(() => {
    api<Usage>('GET', '/admin/metrics').then(setU, () => setU(null))
  }, [])
  if (!u) return null
  const capped = u.egressDailyLimit > 0
  const pct = capped ? (u.egressToday / u.egressDailyLimit) * 100 : 0
  return (
    <section className="card">
      <div className="card-head">
        <h2>{t('pool.usage')}</h2>
        <span className="sub">{t('pool.usageSince', { since: new Date(u.since).toLocaleString() })}</span>
      </div>
      <div className="stats">
        <Stat label={t('pool.egress')} value={formatBytes(u.egressToday)} sub={capped ? t('stat.of', { total: formatBytes(u.egressDailyLimit) }) : t('unlimited')} tone={toneFor(pct) ?? 'ok'} />
        <Stat label={t('pool.calls')} value={u.total.calls} sub={t('pool.errorsRetries', { errors: String(u.total.errors), retries: String(u.total.retries) })} tone={u.total.errors ? 'warn' : 'ok'} />
        <Stat label={t('pool.units')} value={u.total.quotaUnits.toLocaleString()} />
        <Stat label={t('pool.transfer')} value={formatBytes(u.total.bytesUploaded)} sub={t('pool.down', { n: formatBytes(u.total.bytesDownloaded) })} />
      </div>
    </section>
  )
}

export function Pool() {
  const { t } = useI18n()
  const [drives, setDrives] = useState<DriveAccount[] | null>(null)
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  // ?drive=connected|denied|failed is set by the OAuth callback redirect.
  const [params] = useState(() => new URLSearchParams(location.search))
  const result = params.get('drive')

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
      {result === 'reconnected' && <p className="notice ok" role="status">{t('pool.reconnected')}</p>}
      {result === 'wrong_account' && (
        <p role="alert">{t('pool.wrongAccount', { expected: params.get('expected') ?? '?', got: params.get('got') ?? '?' })}</p>
      )}
      {result === 'denied' && <p className="notice">{t('pool.denied')}</p>}
      {result === 'failed' && <p role="alert">{t('pool.failed')}</p>}
      {needsTunnel && <p className="notice">{t('pool.localhost')}</p>}
      {error && <p role="alert">{error}</p>}
      {drives && drives.length === 0 && <div className="card empty">{t('pool.empty')}</div>}
      {drives && drives.length > 0 && <UsageCard />}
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
