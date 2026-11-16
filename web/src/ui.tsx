/* eslint-disable react-refresh/only-export-components */
// Small presentational building blocks shared by pages.
import type { ReactNode } from 'react'

const paths = {
  overview: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  files: 'M4 4h6l2 2h8v13a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1z',
  file: 'M6 2h8l5 5v14a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1zM14 2v5h5',
  pool: 'M3 6c0-1.7 4-3 9-3s9 1.3 9 3-4 3-9 3-9-1.3-9-3zM3 6v6c0 1.7 4 3 9 3s9-1.3 9-3V6M3 12v6c0 1.7 4 3 9 3s9-1.3 9-3v-6',
  users: 'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM2 21v-1a6 6 0 0 1 12 0v1M16 3.5a4 4 0 0 1 0 7M22 21v-1a6 6 0 0 0-4-5.6',
  settings: 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z',
  upload: 'M12 16V4M7 9l5-5 5 5M4 20h16',
  download: 'M12 4v12M7 11l5 5 5-5M4 20h16',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13',
  plus: 'M12 5v14M5 12h14',
  logout: 'M15 4h4v16h-4M10 8l-4 4 4 4M6 12h11',
  x: 'M6 6l12 12M18 6L6 18',
  bell: 'M6 8a6 6 0 1 1 12 0c0 7 3 9 3 9H3s3-2 3-9M10.3 21a1.9 1.9 0 0 0 3.4 0',
  share: 'M10 14a4 4 0 0 0 5.7 0l3.6-3.6a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3.6 3.6a4 4 0 0 0 5.7 5.7l1-1',
}

export type IconName = keyof typeof paths

export function Icon({ name }: { name: IconName }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={paths[name]} />
    </svg>
  )
}

export type Tone = 'ok' | 'warn' | 'danger' | 'info' | undefined

export function Stat({ label, value, sub, tone }: { label: string; value: ReactNode; sub?: ReactNode; tone?: Tone }) {
  return (
    <div className="stat">
      <div className="stat-label">
        <span className={`dot ${tone ?? ''}`} />
        {label}
      </div>
      <div className="stat-value">
        {value}
        {sub !== undefined && <small>{sub}</small>}
      </div>
    </div>
  )
}

export function Bar({ label, value, tone }: { label?: string; value: number; tone?: Tone }) {
  const pct = Math.max(0, Math.min(100, value))
  return (
    <div className={label ? 'bar' : 'bar bare'}>
      {label && <span>{label}</span>}
      <div className="track" role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label={label}>
        <div className={`fill ${tone ?? ''}`} style={{ width: `${pct}%` }} />
      </div>
      <span>{Math.round(pct)}%</span>
    </div>
  )
}

export const toneFor = (pct: number): Tone => (pct >= 90 ? 'danger' : pct >= 75 ? 'warn' : undefined)

/**
 * Capacity map: `total` cells split into Pinakes data, other data on the
 * account, in-flight reservations and free space.
 */
export function Cells({ pinakes, foreign, reserved = 0, total = 48 }: { pinakes: number; foreign: number; reserved?: number; total?: number }) {
  const n = (f: number) => (f > 0 ? Math.max(1, Math.round(f * total)) : 0)
  const p = n(pinakes)
  const r = Math.min(n(reserved), total - p)
  const f = Math.min(n(foreign), total - p - r)
  const cls = Array.from({ length: total }, (_, i) => (i < p ? 'p' : i < p + r ? 'r' : i < p + r + f ? 'f' : ''))
  return (
    <div className="cells" aria-hidden="true">
      {cls.map((c, i) => (
        <i key={i} className={c} />
      ))}
    </div>
  )
}
