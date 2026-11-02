import { useEffect, useState, type FormEvent } from 'react'
import { api, errorText, formatBytes, type Entry, type User } from '../api'

type Crumb = { id: string | null; name: string }

export function Files({ me }: { me: User }) {
  const [path, setPath] = useState<Crumb[]>([{ id: null, name: 'Dosyalarım' }])
  const [entries, setEntries] = useState<Entry[]>([])
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  const folder = path[path.length - 1]
  const reload = () => setVersion((v) => v + 1)

  useEffect(() => {
    api<Entry[]>('GET', '/files' + (folder.id ? `?folderId=${folder.id}` : '')).then(
      (list) => {
        setEntries(list)
        setError('')
      },
      (e) => setError(errorText(e)),
    )
  }, [folder.id, version])

  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = e.currentTarget
    const name = new FormData(form).get('name') as string
    try {
      await api('POST', '/folders', { name, parentId: folder.id ?? '' })
      form.reset()
      reload()
    } catch (err) {
      setError(errorText(err))
    }
  }

  async function remove(entry: Entry) {
    try {
      await api('DELETE', `/files/${entry.id}`)
      reload()
    } catch (err) {
      setError(errorText(err))
    }
  }

  const pct = me.quotaBytes > 0 ? Math.min(100, (me.usedBytes / me.quotaBytes) * 100) : 0

  return (
    <section>
      <div className="quota">
        <meter min={0} max={100} value={pct} aria-label="Kota kullanımı" />
        <span>
          {formatBytes(me.usedBytes)} / {formatBytes(me.quotaBytes)}
        </span>
        <p className="muted">Kota kişisel bir mantıksal limittir; Drive'da sizin için fiziksel alan ayırmaz.</p>
      </div>

      <nav aria-label="Konum" className="crumbs">
        {path.map((c, i) => (
          <button key={c.id ?? 'root'} className="link" disabled={i === path.length - 1} onClick={() => setPath(path.slice(0, i + 1))}>
            {c.name}
          </button>
        ))}
      </nav>

      <form className="row" onSubmit={create}>
        <input name="name" placeholder="Yeni klasör adı" required aria-label="Yeni klasör adı" />
        <button>Klasör oluştur</button>
      </form>
      {error && <p role="alert">{error}</p>}

      {entries.length === 0 ? (
        <p className="muted">Bu klasör boş.</p>
      ) : (
        <ul className="entries">
          {entries.map((e) => (
            <li key={e.id}>
              {e.kind === 'folder' ? (
                <button className="link" onClick={() => setPath([...path, { id: e.id, name: e.name }])}>
                  📁 {e.name}
                </button>
              ) : (
                <span>📄 {e.name}</span>
              )}
              <button className="danger" onClick={() => remove(e)} aria-label={`${e.name} sil`}>
                Sil
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
