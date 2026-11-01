import { useEffect, useState } from 'react'

type Health = { status: 'ok' | 'degraded'; db: 'ok' | 'down' }

export default function App() {
  const [health, setHealth] = useState<Health | 'unreachable' | null>(null)

  useEffect(() => {
    fetch('/api/v1/health')
      .then((r) => r.json() as Promise<Health>)
      .then(setHealth, () => setHealth('unreachable'))
  }, [])

  return (
    <main>
      <h1>Pinakes</h1>
      <p role="status">
        Sunucu durumu:{' '}
        {health === null ? 'kontrol ediliyor…' : health === 'unreachable' ? 'erişilemiyor' : health.status}
      </p>
    </main>
  )
}
