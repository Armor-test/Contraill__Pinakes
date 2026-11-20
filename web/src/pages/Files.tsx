import { useEffect, useRef, useState, type DragEvent, type FormEvent, type ReactNode } from 'react'
import { api, errorText, formatBytes, unlimited, type Entry, type User } from '../api'
import { useI18n } from '../i18n'
import { Bar, Icon } from '../ui'
import { uploadFile } from '../upload'
import { ShareForm } from './Shares'

type Crumb = { id: string | null; name: string }
type Job = { key: number; name: string; sent: number; total: number; state: 'queued' | 'running' | 'paused' | 'done' | 'error'; error?: string; uploadId?: string }
type Queued = { key: number; file: File; folder: string | null }

export function Files({ me, onChange, setCrumbs, shareBase, sharing }: { me: User; onChange: () => void; setCrumbs: (n: ReactNode) => void; shareBase: string; sharing: boolean }) {
  const { t, lang } = useI18n()
  const [path, setPath] = useState<Crumb[]>([{ id: null, name: '' }])
  const [entries, setEntries] = useState<Entry[] | null>(null)
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  const [jobs, setJobs] = useState<Job[]>([])
  const [dragging, setDragging] = useState(false)
  const [sharingFile, setSharingFile] = useState<Entry | null>(null)
  const input = useRef<HTMLInputElement>(null)
  const abort = useRef<AbortController | null>(null)
  const queue = useRef<Queued[]>([])
  const paused = useRef(new Map<number, Queued>())
  const running = useRef(false)
  const folder = path[path.length - 1]
  const reload = () => setVersion((v) => v + 1)

  useEffect(() => {
    api<Entry[]>('GET', '/files' + (folder.id ? `?folderId=${folder.id}` : '')).then(
      (list) => {
        setEntries(list)
        setError('')
      },
      (e) => setError(errorText(e, t)),
    )
  }, [folder.id, version, t])

  useEffect(() => {
    setCrumbs(
      path.map((c, i) => (
        <span key={c.id ?? 'root'} style={{ display: 'contents' }}>
          {i > 0 && <span className="sep">/</span>}
          <button disabled={i === path.length - 1} onClick={() => setPath(path.slice(0, i + 1))}>
            {c.id === null ? t('files.root') : c.name}
          </button>
        </span>
      )),
    )
    return () => setCrumbs(null)
  }, [path, t, setCrumbs])

  const patch = (key: number, p: Partial<Job>) => setJobs((js) => js.map((j) => (j.key === key ? { ...j, ...p } : j)))

  // One file at a time keeps browser memory at a single 64 MiB chunk.
  async function drain() {
    if (running.current) return
    running.current = true
    while (queue.current.length) {
      const job = queue.current.shift()!
      abort.current = new AbortController()
      patch(job.key, { state: 'running' })
      const signal = abort.current.signal
      try {
        await uploadFile(job.file, job.folder, (p) => patch(job.key, { sent: p.sent }), signal, (uploadId) => patch(job.key, { uploadId }))
        patch(job.key, { state: 'done', sent: job.file.size })
      } catch (e) {
        if (signal.reason === 'pause') {
          paused.current.set(job.key, job)
          patch(job.key, { state: 'paused' })
          continue
        }
        patch(job.key, { state: 'error', error: e instanceof DOMException ? t('files.cancel') : errorText(e, t) })
      }
      reload()
      onChange()
    }
    running.current = false
  }

  // Resuming re-creates the session with the same file key: the server returns
  // the paused session and only the missing chunks are sent.
  function resume(key: number) {
    const job = paused.current.get(key)
    if (!job) return
    paused.current.delete(key)
    queue.current.unshift(job)
    patch(key, { state: 'queued' })
    void drain()
  }

  function cancelPaused(j: Job) {
    paused.current.delete(j.key)
    if (j.uploadId) void api('DELETE', `/uploads/${j.uploadId}`).catch(() => {})
    setJobs((js) => js.filter((x) => x.key !== j.key))
  }

  function enqueue(files: FileList | null) {
    if (!files?.length) return
    const added = [...files].map((file, i) => ({ key: Date.now() + i, file, folder: folder.id }))
    queue.current.push(...added)
    setJobs((js) => [...js.filter((j) => j.state !== 'done'), ...added.map((a) => ({ key: a.key, name: a.file.name, sent: 0, total: a.file.size, state: 'queued' as const }))])
    void drain()
  }

  async function createFolder(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = e.currentTarget
    try {
      await api('POST', '/folders', { name: new FormData(form).get('name'), parentId: folder.id ?? '' })
      form.reset()
      reload()
    } catch (err) {
      setError(errorText(err, t))
    }
  }

  async function remove(entry: Entry) {
    if (entry.kind === 'file' && !confirm(t('files.deleteConfirm', { name: entry.name }))) return
    try {
      await api('DELETE', `/files/${entry.id}`)
      reload()
      onChange()
    } catch (err) {
      setError(errorText(err, t))
    }
  }

  const onDrop = (e: DragEvent) => {
    e.preventDefault()
    setDragging(false)
    enqueue(e.dataTransfer.files)
  }
  const date = new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' })

  return (
    <>
      <div className="page-head">
        <div>
          <h1>{folder.id === null ? t('files.root') : folder.name}</h1>
          <p>{t('files.sub')}</p>
        </div>
        <div className="actions">
          <form className="row" onSubmit={createFolder}>
            <input name="name" placeholder={t('files.newFolder')} aria-label={t('files.newFolder')} required />
            <button className="btn">{t('files.createFolder')}</button>
          </form>
          <button className="btn primary" onClick={() => input.current?.click()}>
            <Icon name="upload" />
            {t('files.upload')}
          </button>
          <input ref={input} type="file" multiple hidden onChange={(e) => { enqueue(e.target.files); e.target.value = '' }} />
        </div>
      </div>

      {error && <p role="alert">{error}</p>}
      {sharingFile && <ShareForm key={sharingFile.id} file={sharingFile} base={shareBase} onDone={() => {}} onClose={() => setSharingFile(null)} />}

      {jobs.length > 0 && (
        <section className="card uploads" aria-live="polite">
          {jobs.map((j) => (
            <div key={j.key} className="upload-row">
              <span className="name">{j.name}</span>
              {j.state === 'error' ? (
                <span role="alert">{t('files.failed', { reason: j.error ?? '' })}</span>
              ) : (
                <Bar value={j.total ? (j.sent / j.total) * 100 : 100} tone={j.state === 'done' ? 'ok' : undefined} />
              )}
              {j.state === 'running' ? (
                <span className="row">
                  <button className="btn ghost" onClick={() => abort.current?.abort('pause')}>{t('files.pause')}</button>
                  <button className="btn ghost" onClick={() => abort.current?.abort('cancel')}>{t('files.cancel')}</button>
                </span>
              ) : j.state === 'paused' ? (
                <span className="row">
                  <button className="btn ghost" onClick={() => resume(j.key)}>{t('files.resume')}</button>
                  <button className="btn ghost" onClick={() => cancelPaused(j)}>{t('files.cancel')}</button>
                </span>
              ) : (
                <span className="dim mono muted" style={{ fontSize: 12 }}>{j.state === 'done' ? t('files.done') : formatBytes(j.total)}</span>
              )}
            </div>
          ))}
        </section>
      )}

      <div
        className={`table-wrap ${dragging ? 'drop-hint' : ''}`}
        onDragOver={(e) => { e.preventDefault(); setDragging(true) }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
      >
        {entries && entries.length === 0 ? (
          <div className="empty">{dragging ? t('files.drop') : t('files.empty')}</div>
        ) : (
          <table>
            <thead>
              <tr>
                <th>{t('files.name')}</th>
                <th className="num">{t('files.size')}</th>
                <th className="hide-sm">{t('files.added')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {(entries ?? []).map((e) => (
                <tr key={e.id}>
                  <td>
                    <div className="name-cell">
                      <Icon name={e.kind === 'folder' ? 'files' : 'file'} />
                      {e.kind === 'folder' ? (
                        <button className="link" onClick={() => setPath([...path, { id: e.id, name: e.name }])}>{e.name}</button>
                      ) : (
                        <span>{e.name}</span>
                      )}
                      {e.available === false && <span className="pill danger" title={t('files.unavailableHint')}>{t('files.unavailable')}</span>}
                    </div>
                  </td>
                  <td className="num">{e.kind === 'file' ? formatBytes(e.size) : '—'}</td>
                  <td className="dim hide-sm">{date.format(new Date(e.createdAt))}</td>
                  <td>
                    <div className="row-actions">
                      {e.kind === 'file' && sharing && (
                        <button className="btn ghost icon" onClick={() => setSharingFile(e)} aria-label={t('shares.share', { name: e.name })} title={t('shares.share', { name: e.name })}>
                          <Icon name="share" />
                        </button>
                      )}
                      {e.kind === 'file' && e.available !== false && (
                        <a className="btn ghost icon" href={`/api/v1/files/${e.id}/content`} download={e.name} aria-label={t('files.download', { name: e.name })} title={t('files.download', { name: e.name })}>
                          <Icon name="download" />
                        </a>
                      )}
                      <button className="btn ghost icon danger" onClick={() => remove(e)} aria-label={t('files.delete', { name: e.name })} title={t('files.delete', { name: e.name })}>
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
      <p className="muted" style={{ margin: 0, fontSize: 12.5 }}>
        {formatBytes(me.usedBytes)} / {unlimited(me.quotaBytes) ? t('unlimited') : formatBytes(me.quotaBytes)} · {t('files.quotaNote')}
      </p>
    </>
  )
}
