import { useEffect, useState, type FormEvent } from 'react'
import { api, ApiError, errorText, formatBytes, type DriveAccount } from '../api'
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

type Creds = { email: string; password: string; note: string }

/**
 * Optional saved Google sign-in. Every action needs the Owner's password again
 * (a 5-minute window per session); the details are shown for copying and never
 * sent to Google by Pinakes.
 */
function Vault({ d, onChange }: { d: DriveAccount; onChange: () => void }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [unlocked, setUnlocked] = useState(false)
  const [shown, setShown] = useState<Creds | null>(null)
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState('')
  const path = `/admin/drives/${d.id}/credentials`
  const run = async (fn: () => Promise<void>) => {
    try {
      setError('')
      await fn()
    } catch (e) {
      if (e instanceof ApiError && e.code === 'confirm_required') setUnlocked(false) // window expired
      setError(errorText(e, t))
    }
  }
  const unlock = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const password = new FormData(e.currentTarget).get('password')
    void run(async () => {
      await api('POST', '/auth/confirm', { password })
      setUnlocked(true)
      if (d.hasCredentials) setShown(await api<Creds>('POST', `${path}/reveal`))
    })
  }
  const save = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Creds
    void run(async () => {
      await api('PUT', path, f)
      setShown(f)
      onChange()
    })
  }
  const copy = (text: string) =>
    navigator.clipboard.writeText(text).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    })

  if (!open) {
    return (
      <button className="btn ghost" onClick={() => setOpen(true)}>
        {t('pool.signin')} {d.hasCredentials && <span className="dot ok" />}
      </button>
    )
  }
  const email = shown?.email || d.email
  return (
    <div className="vault">
      <p className="muted">{t('pool.signinNote')}</p>
      {!unlocked ? (
        <form key="unlock" className="row" onSubmit={unlock}>
          <input name="password" type="password" required autoFocus autoComplete="current-password" placeholder={t('pool.signinOwnerPassword')} aria-label={t('pool.signinOwnerPassword')} />
          <button className="btn">{t('pool.signinUnlock')}</button>
        </form>
      ) : (
        // Distinct keys: reusing the unlock form's input would carry the typed Pinakes password into this form.
        <form key="edit" className="vault-form" onSubmit={save}>
          <input name="email" defaultValue={email} placeholder={t('pool.signinEmail')} aria-label={t('pool.signinEmail')} autoComplete="off" />
          <div className="row">
            <input name="password" type="text" defaultValue={shown?.password} placeholder={t('pool.signinPassword')} aria-label={t('pool.signinPassword')} autoComplete="off" spellCheck={false} />
            {shown?.password && (
              <button type="button" className="btn ghost" onClick={() => copy(shown.password)}>{copied ? t('pool.signinCopied') : t('pool.signinCopy')}</button>
            )}
          </div>
          <input name="note" defaultValue={shown?.note} placeholder={t('pool.signinNoteField')} aria-label={t('pool.signinNoteField')} />
          <div className="row">
            <button className="btn">{t('pool.signinSave')}</button>
            <a className="btn ghost" href={`https://accounts.google.com/AccountChooser?Email=${encodeURIComponent(email)}&continue=https://drive.google.com/`} target="_blank" rel="noreferrer noopener">
              {t('pool.signinGoogle')}
            </a>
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

export type Job = {
  id: string
  kind: 'drain' | 'rebalance'
  driveId?: string
  plan?: Record<string, number>
  state: 'RUNNING' | 'PAUSED' | 'DONE' | 'CANCELLED'
  total: number
  moved: number
  movedBytes: number
  failures: { name: string; index: number; error: string }[]
  waiting?: string
  finishedAt?: string
}

const isActive = (j?: Job | null) => j?.state === 'RUNNING' || j?.state === 'PAUSED'

/** Progress of the current (or just finished) drain or rebalance, with its controls. */
function JobCard({ job, drives, onChange }: { job: Job; drives: DriveAccount[]; onChange: () => void }) {
  const { t } = useI18n()
  const email = drives.find((d) => d.id === job.driveId)?.email ?? ''
  const planned = job.kind === 'drain' ? 0 : Object.values(job.plan ?? {}).reduce((a, b) => a + b, 0)
  const pct = job.kind === 'drain' ? (job.total ? (job.moved / job.total) * 100 : 100) : planned ? (job.movedBytes / planned) * 100 : 100
  const act = (action: string) => api('POST', `/admin/jobs/${job.id}/${action}`).then(onChange, () => {})
  return (
    <section className="card job" aria-live="polite">
      <div className="card-head">
        <h2>{job.kind === 'drain' ? t('job.drain', { email }) : t('job.rebalance')}</h2>
        <span className={`pill ${job.state === 'DONE' ? 'ok' : job.state === 'RUNNING' ? 'info' : ''}`}>{t(`job.state.${job.state}` as Key)}</span>
      </div>
      <Bar label={t('job.progress', { moved: String(job.moved), bytes: formatBytes(job.movedBytes) })} value={Math.min(100, pct)} tone="ok" />
      {job.waiting && isActive(job) && <p className="notice">{t(`job.waiting.${job.waiting}` as Key)}</p>}
      {job.failures.length > 0 && (
        <details>
          <summary className="link">{t('job.failures', { n: String(job.failures.length) })}</summary>
          <ul className="affected">{job.failures.map((f, i) => <li key={i}>{f.name} #{f.index} · <span className="mono muted">{f.error}</span></li>)}</ul>
        </details>
      )}
      {isActive(job) && (
        <div className="row">
          {job.state === 'RUNNING' ? (
            <button className="btn ghost" onClick={() => act('pause')}>{t('job.pause')}</button>
          ) : (
            <button className="btn ghost" onClick={() => act('resume')}>{t('job.resume')}</button>
          )}
          <button className="btn ghost danger" onClick={() => act('cancel')}>{t('job.cancel')}</button>
        </div>
      )}
    </section>
  )
}

type DrainPlan = { files: number; bytes: number; unfinishedUploads: number; freeElsewhere: number; enough: boolean }

/** "Move data off": shows the plan first, then starts the drain. */
function Drain({ d, onChange }: { d: DriveAccount; onChange: () => void }) {
  const { t } = useI18n()
  const [plan, setPlan] = useState<DrainPlan | null>(null)
  const [error, setError] = useState('')
  const load = () => api<DrainPlan>('GET', `/admin/drives/${d.id}/drain`).then(setPlan, (e) => setError(errorText(e, t)))
  const start = () =>
    api('POST', `/admin/drives/${d.id}/drain`).then(
      () => {
        setPlan(null)
        onChange()
      },
      (e) => setError(errorText(e, t)),
    )
  if (!plan) {
    return (
      <>
        <button className="btn ghost" onClick={load}>{t('pool.drain')}</button>
        {error && <p role="alert">{error}</p>}
      </>
    )
  }
  const free = plan.freeElsewhere < 0 ? t('unlimited') : formatBytes(plan.freeElsewhere)
  return (
    <div className="vault">
      <p className="muted">{t('pool.drainPlan', { files: String(plan.files), bytes: formatBytes(plan.bytes), free })}</p>
      {plan.unfinishedUploads > 0 && <p className="muted">{t('pool.drainUploads', { n: String(plan.unfinishedUploads) })}</p>}
      {!plan.enough && <p role="alert">{t('err.no_space')}</p>}
      <div className="row">
        <button className="btn primary" disabled={!plan.enough} onClick={start}>{t('pool.drainStart')}</button>
        <button className="btn ghost" onClick={() => setPlan(null)}>{t('files.cancel')}</button>
      </div>
      {error && <p role="alert">{error}</p>}
    </div>
  )
}

/** Pool-wide rebalance: plan first, then start. */
function Rebalance({ disabled, onChange }: { disabled: boolean; onChange: () => void }) {
  const { t } = useI18n()
  const [plan, setPlan] = useState<{ bytes: number; averageFill: number } | null>(null)
  const [error, setError] = useState('')
  const load = () => api<{ bytes: number; averageFill: number }>('GET', '/admin/rebalance').then(setPlan, (e) => setError(errorText(e, t)))
  return (
    <>
      <button className="btn ghost" disabled={disabled} onClick={load}>{t('pool.rebalance')}</button>
      {plan && (
        <div className="popover card" role="dialog" aria-label={t('pool.rebalance')}>
          <p>{plan.bytes > 0 ? t('pool.rebalancePlan', { bytes: formatBytes(plan.bytes), avg: String(Math.round(plan.averageFill * 100)) }) : t('err.balanced')}</p>
          <div className="row">
            {plan.bytes > 0 && (
              <button className="btn primary" onClick={() => api('POST', '/admin/rebalance').then(() => { setPlan(null); onChange() }, (e) => setError(errorText(e, t)))}>
                {t('pool.rebalanceStart')}
              </button>
            )}
            <button className="btn ghost" onClick={() => setPlan(null)}>{t('files.cancel')}</button>
          </div>
          {error && <p role="alert">{error}</p>}
        </div>
      )}
    </>
  )
}

type Reconciliation = {
  referenced: number
  queued: number
  missingCount: number
  missing: { kind: string; name: string; index: number }[]
  orphanCount: number
  orphanBytes: number
  deletable: number
  foreignCount: number
  graceHours: number
}

/** Compares the account's Drive folder with the database; deleting orphans needs the password again. */
function Consistency({ driveId }: { driveId: string }) {
  const { t } = useI18n()
  const [rep, setRep] = useState<Reconciliation | null>(null)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const check = async () => {
    setBusy(true)
    setMsg('')
    try {
      setRep(await api<Reconciliation>('GET', `/admin/drives/${driveId}/reconcile`))
    } catch (e) {
      setMsg(errorText(e, t))
    } finally {
      setBusy(false)
    }
  }
  const clean = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const password = new FormData(e.currentTarget).get('password')
    try {
      await api('POST', '/auth/confirm', { password })
      const { queued } = await api<{ queued: number }>('POST', `/admin/drives/${driveId}/orphans/delete`)
      setMsg(t('pool.orphansQueued', { n: String(queued) }))
      setRep(null)
    } catch (err) {
      setMsg(errorText(err, t))
    }
  }
  return (
    <div className="consistency">
      <button className="btn ghost" disabled={busy} onClick={check}>{busy ? t('pool.checking') : t('pool.check')}</button>
      {rep && (
        <div>
          <p className="muted">
            {t('pool.checkSummary', { used: String(rep.referenced), queued: String(rep.queued), orphans: String(rep.orphanCount), foreign: String(rep.foreignCount) })}
          </p>
          {rep.missingCount > 0 && (
            <p className="notice" role="alert">
              {t('pool.missing', { n: String(rep.missingCount) })} {rep.missing.slice(0, 5).map((m) => m.name).join(', ')}
            </p>
          )}
          {rep.orphanCount > rep.deletable && <p className="muted">{t('pool.orphansYoung', { n: String(rep.orphanCount - rep.deletable), h: String(rep.graceHours) })}</p>}
          {rep.deletable > 0 && (
            <form key="orphans" className="row" onSubmit={clean}>
              <input name="password" type="password" required autoComplete="current-password" placeholder={t('pool.signinOwnerPassword')} aria-label={t('pool.signinOwnerPassword')} />
              <button className="btn danger">{t('pool.orphansDelete', { n: String(rep.deletable), size: formatBytes(rep.orphanBytes) })}</button>
            </form>
          )}
        </div>
      )}
      {msg && <p role="status">{msg}</p>}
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

function DriveCard({ d, vault, busy, onChange, onError }: { d: DriveAccount; vault: boolean; busy: boolean; onChange: () => void; onError: (s: string) => void }) {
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
      {d.auth === 'OK' && <Consistency driveId={d.id} />}
      <div className="drive-actions">
        {vault && <Vault d={d} onChange={onChange} />}
        <div className="drive-actions push">
          {d.objects > 0 && d.storage !== 'DRAINING' && !busy && <Drain d={d} onChange={onChange} />}
          {d.status === 'AUTH_REQUIRED' ? (
            <button className="btn primary" onClick={() => connect(onError, t, d.id)}>{t('pool.reconnect')}</button>
          ) : d.storage === 'DRAINING' ? null : (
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
  const [vault, setVault] = useState(false)
  useEffect(() => {
    api<{ credentialVault: boolean }>('GET', '/admin/settings').then((s) => setVault(s.credentialVault), () => {})
  }, [])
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

  // The latest job; polled while one is active so progress and counters move.
  const [job, setJob] = useState<Job | null>(null)
  useEffect(() => {
    api<Job[]>('GET', '/admin/jobs').then((js) => {
      const j = js[0]
      // Show the running job, or one that finished within the last hour.
      setJob(j && (isActive(j) || (j.finishedAt && Date.now() - Date.parse(j.finishedAt) < 60 * 60_000)) ? j : null)
    }, () => {})
  }, [version])
  const active = isActive(job)
  useEffect(() => {
    if (!active) return
    const timer = setInterval(() => setVersion((v) => v + 1), 3000)
    return () => clearInterval(timer)
  }, [active])

  const needsTunnel = location.protocol === 'http:' && location.hostname !== 'localhost' && location.hostname !== '127.0.0.1'

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.pool')}</h1>
          <p>{t('pool.sub')}</p>
        </div>
        <div className="actions">
          {drives && drives.length > 1 && <Rebalance disabled={active} onChange={() => setVersion((v) => v + 1)} />}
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
      {job && drives && <JobCard job={job} drives={drives} onChange={() => setVersion((v) => v + 1)} />}
      {drives && drives.length > 0 && <UsageCard />}
      {drives && drives.length > 0 && (
        <section className="card">
          <div className="drives">
            {drives.map((d) => (
              <DriveCard key={d.id} d={d} vault={vault} busy={active} onChange={() => setVersion((v) => v + 1)} onError={setError} />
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
