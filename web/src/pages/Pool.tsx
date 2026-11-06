import { useEffect, useState } from 'react'
import { api, errorText, formatBytes, type DriveAccount } from '../api'
import { useI18n, type Key } from '../i18n'
import { Bar, Cells, Icon, toneFor } from '../ui'

const statusTone = { ACTIVE: 'ok', AUTH_REQUIRED: 'danger', DISABLED: 'warn' } as const

export function DriveSummary({ d }: { d: DriveAccount }) {
  const { t } = useI18n()
  const limit = d.quotaLimit
  const total = limit ? (d.quotaUsage / limit) * 100 : 0
  return (
    <div className="drive-head">
      <strong title={d.email}>{d.email}</strong>
      <span className="mono muted" style={{ fontSize: 12 }}>{limit ? `${Math.round(total)}%` : formatBytes(d.storedBytes)}</span>
      <span className={`pill ${statusTone[d.status]}`}>{t(`status.${d.status}` as Key)}</span>
    </div>
  )
}

function DriveCard({ d, onRemove }: { d: DriveAccount; onRemove: () => void }) {
  const { t } = useI18n()
  const limit = d.quotaLimit
  const pinakes = limit ? d.storedBytes / limit : 0
  const foreign = limit ? Math.max(0, d.quotaUsage - d.storedBytes) / limit : 0
  const totalPct = limit ? (d.quotaUsage / limit) * 100 : 0
  return (
    <article className={`drive ${d.status === 'ACTIVE' ? '' : 'bad'}`}>
      <div className="drive-head">
        <strong title={d.email}>{d.email}</strong>
        <span className={`pill ${statusTone[d.status]}`}>{t(`status.${d.status}` as Key)}</span>
      </div>
      <Cells pinakes={pinakes} foreign={foreign} />
      <div>
        <Bar label={t('pool.pinakes')} value={pinakes * 100} tone="ok" />
        <Bar label={t('pool.total')} value={totalPct} tone={toneFor(totalPct)} />
      </div>
      <div className="meta">
        <span>{t('pool.objects', { n: String(d.objects) })} · {formatBytes(d.storedBytes)}</span>
        <span>{limit ? formatBytes(limit) : t('pool.unlimited')}</span>
      </div>
      <div className="row" style={{ justifyContent: 'flex-end' }}>
        <button
          className="btn ghost danger"
          disabled={d.objects > 0}
          title={d.objects > 0 ? t('pool.holdsData') : undefined}
          onClick={onRemove}
          aria-label={t('pool.disconnect', { email: d.email })}
        >
          <Icon name="x" />
          {t('pool.disconnectShort')}
        </button>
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

  async function connect() {
    try {
      const { url } = await api<{ url: string }>('POST', '/admin/drives/connect')
      location.href = url
    } catch (e) {
      setError(errorText(e, t))
    }
  }

  async function remove(d: DriveAccount) {
    if (!confirm(t('pool.disconnectConfirm', { email: d.email }))) return
    try {
      await api('DELETE', `/admin/drives/${d.id}`)
      setVersion((v) => v + 1)
    } catch (e) {
      setError(errorText(e, t))
    }
  }

  const needsTunnel = location.protocol === 'http:' && location.hostname !== 'localhost' && location.hostname !== '127.0.0.1'

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.pool')}</h1>
          <p>{t('pool.sub')}</p>
        </div>
        <div className="actions">
          <button className="btn primary" onClick={connect}>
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
              <DriveCard key={d.id} d={d} onRemove={() => remove(d)} />
            ))}
          </div>
          <div className="legend">
            <span><i style={{ background: 'var(--ok-cell)' }} />{t('pool.legendPinakes')}</span>
            <span><i style={{ background: 'var(--foreign)' }} />{t('pool.legendForeign')}</span>
            <span><i style={{ background: 'var(--cell-empty)' }} />{t('pool.legendFree')}</span>
          </div>
        </section>
      )}
    </>
  )
}
