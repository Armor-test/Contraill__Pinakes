import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes } from '../api'
import { useI18n } from '../i18n'
import { Icon } from '../ui'

type Info = { hasPassword: boolean; unlocked: boolean; name?: string; size?: number; downloadsLeft?: number }

/** The page an anonymous visitor sees for /s/{slug}. */
export function PublicShare({ slug }: { slug: string }) {
  const { t } = useI18n()
  const [info, setInfo] = useState<Info | null | 'gone'>(null)
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  const base = `/public/shares/${encodeURIComponent(slug)}`

  useEffect(() => {
    api<Info>('GET', base).then(setInfo, () => setInfo('gone'))
  }, [base, version])

  async function unlock(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    try {
      await api('POST', `${base}/unlock`, { password: new FormData(e.currentTarget).get('password') })
      setError('')
      setVersion((v) => v + 1)
    } catch (err) {
      setError(errorText(err, t))
    }
  }

  return (
    <div className="auth">
      <div className="auth-card">
        <div className="brand"><img src="/icon.svg" alt="" />Pinakes</div>
        <section className="card" style={{ display: 'grid', gap: 14 }}>
          {info === null && <p className="muted">{t('loading')}</p>}
          {info === 'gone' && <p className="muted">{t('public.unavailable')}</p>}
          {info && info !== 'gone' && !info.unlocked && (
            <form className="auth-card" onSubmit={unlock}>
              <p className="muted" style={{ margin: 0 }}>{t('public.locked')}</p>
              <input name="password" type="password" required autoFocus aria-label={t('auth.password')} placeholder={t('auth.password')} />
              <button className="btn primary">{t('public.unlock')}</button>
            </form>
          )}
          {info && info !== 'gone' && info.unlocked && (
            <>
              <div className="name-cell" style={{ fontSize: 15 }}>
                <Icon name="file" />
                <strong style={{ fontWeight: 500, overflowWrap: 'anywhere' }}>{info.name}</strong>
              </div>
              <div className="meta mono muted" style={{ fontSize: 12.5 }}>
                {formatBytes(info.size ?? 0)}
                {info.downloadsLeft !== undefined && ` · ${t('public.left', { n: String(info.downloadsLeft) })}`}
              </div>
              {info.downloadsLeft === 0 ? (
                <p className="muted">{t('err.share_exhausted')}</p>
              ) : (
                <a className="btn primary" style={{ justifyContent: 'center', height: 36 }} href={`/api/v1${base}/content`} download={info.name}>
                  <Icon name="download" />
                  {t('public.download')}
                </a>
              )}
            </>
          )}
          {error && <p role="alert">{error}</p>}
        </section>
      </div>
    </div>
  )
}
