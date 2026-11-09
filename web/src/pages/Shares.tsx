import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, errorText, shareUrl, type Entry, type Share } from '../api'
import { useI18n } from '../i18n'
import { Icon } from '../ui'

/** Read-only link with a copy button; falls back to selecting the text where the
 *  clipboard API is unavailable (plain-HTTP LAN origins). */
export function LinkField({ url }: { url: string }) {
  const { t } = useI18n()
  const ref = useRef<HTMLInputElement>(null)
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    ref.current?.select()
    try {
      await navigator.clipboard.writeText(url)
      setCopied(true)
    } catch {
      document.execCommand?.('copy')
    }
  }
  return (
    <div className="row link-field">
      <input ref={ref} readOnly value={url} aria-label={t('shares.link')} className="mono" onFocus={(e) => e.currentTarget.select()} />
      <button className="btn" onClick={copy}>{copied ? t('shares.copied') : t('shares.copy')}</button>
    </div>
  )
}

export function ShareForm({ file, base, onDone, onClose }: { file: Entry; base: string; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n()
  const [error, setError] = useState('')
  const [created, setCreated] = useState<Share | null>(null)

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const f = new FormData(e.currentTarget)
    const expires = f.get('expiresAt') as string
    try {
      const sh = await api<Share>('POST', '/shares', {
        fileId: file.id,
        password: f.get('password') || undefined,
        expiresAt: expires ? new Date(`${expires}T23:59:59`).toISOString() : undefined,
        maxDownloads: Number(f.get('maxDownloads') || 0),
      })
      setCreated(sh)
      onDone()
    } catch (err) {
      setError(errorText(err, t))
    }
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2>{t('shares.title', { name: file.name })}</h2>
        <button className="btn ghost icon" onClick={onClose} aria-label={t('shares.close')}><Icon name="x" /></button>
      </div>
      {created ? (
        <LinkField url={shareUrl(base, created.slug)} />
      ) : (
        <form className="share-form" onSubmit={submit}>
          <label className="field">{t('shares.password')}<input name="password" type="password" autoComplete="new-password" /></label>
          <label className="field">{t('shares.expiresAt')}<input name="expiresAt" type="date" min={new Date().toISOString().slice(0, 10)} /></label>
          <label className="field">{t('shares.maxDownloads')}<input name="maxDownloads" type="number" min={0} defaultValue={0} /></label>
          <button className="btn primary">{t('shares.create')}</button>
        </form>
      )}
      <p className="muted" style={{ margin: '10px 0 0', fontSize: 12.5 }}>{t('shares.privateNote')}</p>
      {error && <p role="alert" style={{ marginTop: 10 }}>{error}</p>}
    </section>
  )
}

export function Shares({ base, enabled }: { base: string; enabled: boolean }) {
  const { t, lang } = useI18n()
  const [shares, setShares] = useState<Share[] | null>(null)
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)

  useEffect(() => {
    api<Share[]>('GET', '/shares').then(setShares, (e) => setError(errorText(e, t)))
  }, [t, version])

  async function revoke(sh: Share) {
    try {
      await api('DELETE', `/shares/${sh.id}`)
      setVersion((v) => v + 1)
    } catch (e) {
      setError(errorText(e, t))
    }
  }
  const date = new Intl.DateTimeFormat(lang, { dateStyle: 'medium' })

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{t('nav.shares')}</h1>
          <p>{t('shares.sub')}</p>
        </div>
      </div>
      {!enabled && <p className="notice">{t('shares.disabled')}</p>}
      {error && <p role="alert">{error}</p>}
      <div className="table-wrap">
        {shares && shares.length === 0 ? (
          <div className="empty">{t('shares.empty')}</div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>{t('shares.file')}</th>
                <th>{t('shares.link')}</th>
                <th className="num">{t('shares.downloads')}</th>
                <th className="hide-sm">{t('shares.expires')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {(shares ?? []).map((sh) => (
                <tr key={sh.id}>
                  <td>
                    <div className="name-cell">
                      <Icon name="file" />
                      <span>{sh.fileName}</span>
                      {sh.hasPassword && <span className="pill">🔒</span>}
                    </div>
                  </td>
                  <td style={{ minWidth: 280 }}><LinkField url={shareUrl(base, sh.slug)} /></td>
                  <td className="num">{sh.downloads}{sh.maxDownloads ? ` / ${sh.maxDownloads}` : ''}</td>
                  <td className="dim hide-sm">{sh.expiresAt ? date.format(new Date(sh.expiresAt)) : t('shares.never')}</td>
                  <td>
                    <div className="row-actions">
                      <button className="btn ghost icon danger" onClick={() => revoke(sh)} aria-label={t('shares.revoke', { name: sh.fileName })} title={t('shares.revoke', { name: sh.fileName })}>
                        <Icon name="trash" />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </>
  )
}
