import { useEffect, useState } from 'react'
import { api, formatBytes, type DriveAccount, type User } from '../api'
import { useI18n } from '../i18n'
import { Bar, Cells, Stat, toneFor } from '../ui'
import { DriveSummary } from './Pool'

export function Overview({ me }: { me: User }) {
  const { t } = useI18n()
  const [drives, setDrives] = useState<DriveAccount[] | null>(null)
  const isOwner = me.role === 'OWNER'

  useEffect(() => {
    if (isOwner) api<DriveAccount[]>('GET', '/admin/drives').then(setDrives, () => setDrives([]))
  }, [isOwner])

  const pct = me.quotaBytes > 0 ? (me.usedBytes / me.quotaBytes) * 100 : 0
  const limited = (drives ?? []).filter((d) => d.quotaLimit > 0)
  const poolFree = limited.reduce((n, d) => n + Math.max(0, d.quotaLimit - d.quotaUsage), 0)
  const active = (drives ?? []).filter((d) => d.status === 'ACTIVE').length

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.overview')}</h1>
          <p>{t('overview.sub')}</p>
        </div>
      </div>
      <div className="stats">
        <Stat label={t('stat.used')} value={formatBytes(me.usedBytes)} sub={t('stat.of', { total: formatBytes(me.quotaBytes) })} tone={toneFor(pct) ?? 'ok'} />
        <Stat label={t('stat.inFlight')} value={formatBytes(me.reservedBytes)} sub={t('stat.uploads')} tone={me.reservedBytes > 0 ? 'info' : undefined} />
        {isOwner && drives && (
          <>
            <Stat label={t('stat.poolFree')} value={formatBytes(poolFree)} sub={t('stat.acrossDrives', { n: String(limited.length) })} tone={drives.length ? 'ok' : 'warn'} />
            <Stat
              label={t('stat.drives')}
              value={drives.length}
              sub={t('stat.active', { n: String(active) })}
              tone={active < drives.length ? 'danger' : drives.length ? 'ok' : 'warn'}
            />
          </>
        )}
      </div>
      <div className={isOwner ? 'split' : ''}>
        <section className="card">
          <div className="card-head">
            <h2>{t('overview.quota')}</h2>
            <span className="sub mono">{formatBytes(me.usedBytes)} / {formatBytes(me.quotaBytes)}</span>
          </div>
          <Cells
            total={96}
            pinakes={me.quotaBytes ? me.usedBytes / me.quotaBytes : 0}
            reserved={me.quotaBytes ? me.reservedBytes / me.quotaBytes : 0}
            foreign={0}
          />
          <div style={{ marginTop: 14 }}>
            <Bar value={pct} tone={toneFor(pct) ?? 'ok'} />
          </div>
          <p className="muted" style={{ margin: '10px 0 0', fontSize: 12.5 }}>{t('files.quotaNote')}</p>
        </section>
        {isOwner && (
          <section className="card">
            <div className="card-head">
              <h2>{t('nav.pool')}</h2>
              <a className="link" href="#/pool">{t('stat.active', { n: String(active) })}</a>
            </div>
            {drives?.length ? (
              <div className="drives" style={{ gridTemplateColumns: '1fr' }}>
                {drives.map((d) => <DriveSummary key={d.id} d={d} />)}
              </div>
            ) : (
              <p className="muted">{t('pool.empty')}</p>
            )}
          </section>
        )}
      </div>
    </>
  )
}
