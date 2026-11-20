import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import { useI18n, isKey } from '../i18n'
import { Icon } from '../ui'

export type Notification = {
  id: string
  kind: string
  level: 'info' | 'warn' | 'danger'
  subject?: string
  driveId?: string
  percent?: number
  count?: number
  at?: string
  dismissable: boolean
}

/** Owner-only bell in the top bar; polls once a minute. */
export function Notifications() {
  const { t } = useI18n()
  const [items, setItems] = useState<Notification[]>([])
  const [open, setOpen] = useState(false)
  const [version, setVersion] = useState(0)
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const load = () => api<Notification[]>('GET', '/admin/notifications').then(setItems, () => {})
    load()
    const timer = setInterval(load, 60_000)
    return () => clearInterval(timer)
  }, [version])

  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => ref.current && !ref.current.contains(e.target as Node) && setOpen(false)
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('mousedown', close)
      document.removeEventListener('keydown', esc)
    }
  }, [open])

  const reason = (code = '') => {
    const k = `notif.reason.${code}`
    return isKey(k) ? t(k) : code
  }
  const text = (n: Notification) => {
    const waiting = `job.waiting.${n.subject}`
    if (n.kind === 'job_waiting' && isKey(waiting)) return t(waiting)
    const key = `notif.${n.kind}`
    const subject = n.kind === 'upload_blocked' ? reason(n.subject) : (n.subject ?? '')
    return isKey(key) ? t(key, { subject, percent: String(n.percent ?? ''), count: String(n.count ?? 1) }) : t('notif.other', { kind: n.kind })
  }
  const danger = items.some((n) => n.level === 'danger')

  return (
    <div className="notif" ref={ref}>
      <button className="btn ghost icon" aria-label={t('notif.title')} aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="bell" />
        {items.length > 0 && <span className={`badge ${danger ? 'danger' : ''}`}>{items.length}</span>}
      </button>
      {open && (
        <div className="notif-panel card" role="dialog" aria-label={t('notif.title')}>
          <div className="card-head"><h2>{t('notif.title')}</h2></div>
          {items.length === 0 && <p className="muted">{t('notif.empty')}</p>}
          <ul>
            {items.map((n) => (
              <li key={n.id} className={n.level}>
                <span className={`dot ${n.level === 'danger' ? 'danger' : n.level === 'warn' ? 'warn' : 'info'}`} />
                <span className="grow">{text(n)}</span>
                {n.driveId && <a className="link" href="#/pool" onClick={() => setOpen(false)}>{t('notif.open')}</a>}
                {n.dismissable && (
                  <button className="btn ghost icon" aria-label={t('notif.dismiss')} onClick={() => api('POST', `/admin/notifications/${n.id}/dismiss`).then(() => setVersion((v) => v + 1))}>
                    <Icon name="x" />
                  </button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}
