import { sha256 } from '@noble/hashes/sha2.js'
import { bytesToHex } from '@noble/hashes/utils.js'
import { api, ApiError, type Entry } from './api'

type UploadSession = { id: string; chunkSize: number; chunkCount: number; receivedChunks: number[] }

export type Progress = { sent: number; total: number }

// Pure-JS SHA-256: WebCrypto is unavailable on plain-HTTP LAN origins.
function hashHex(buf: ArrayBuffer): string {
  return bytesToHex(sha256(new Uint8Array(buf)))
}

function putChunk(url: string, body: ArrayBuffer, checksum: string, onProgress: (sent: number) => void, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.onabort = () => reject(new DOMException('aborted', 'AbortError'))
    xhr.open('PUT', url)
    xhr.setRequestHeader('X-Chunk-SHA256', checksum)
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    xhr.onload = () => {
      if (xhr.status === 204) return resolve()
      let code = 'unknown'
      try {
        code = JSON.parse(xhr.responseText).error ?? code
      } catch {
        // non-JSON error body
      }
      reject(new ApiError(xhr.status, code))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network'))
    xhr.send(body)
  })
}

// Only transient failures are retried; e.g. "no drive" or "drive full" are not.
const retryable = (e: unknown) =>
  e instanceof ApiError && (e.status === 0 || e.code === 'drive_rate_limited' || [500, 502, 504].includes(e.status))

/**
 * Uploads a file chunk by chunk; network errors and 5xx are retried with backoff.
 * The session key describes the file, so choosing the same file again after a
 * failure or page reload resumes where the server stopped.
 */
export async function uploadFile(
  file: File,
  folderId: string | null,
  onProgress: (p: Progress) => void,
  signal: AbortSignal,
  onSession?: (uploadId: string) => void,
): Promise<Entry> {
  const key = bytesToHex(sha256(new TextEncoder().encode([folderId ?? '', file.name, file.size, file.lastModified].join('\n'))))
  const up = await api<UploadSession>('POST', '/uploads', { name: file.name, size: file.size, folderId: folderId ?? '' }, { 'Idempotency-Key': key })
  onSession?.(up.id)
  try {
    const done = new Set(up.receivedChunks)
    let confirmed = 0
    for (let i = 0; i < up.chunkCount; i++) {
      const start = i * up.chunkSize
      const blob = file.slice(start, Math.min(file.size, start + up.chunkSize))
      if (done.has(i)) {
        confirmed += blob.size
        continue
      }
      const buf = await blob.arrayBuffer()
      const checksum = hashHex(buf)
      for (let attempt = 0; ; attempt++) {
        if (signal.aborted) throw new DOMException('aborted', 'AbortError')
        try {
          await putChunk(`/api/v1/uploads/${up.id}/chunks/${i}`, buf, checksum, (sent) =>
            onProgress({ sent: confirmed + sent, total: file.size }),
          signal)
          break
        } catch (e) {
          if (!retryable(e) || attempt >= 4) throw e
          await new Promise((r) => setTimeout(r, 1000 * 2 ** attempt))
        }
      }
      confirmed += blob.size
      onProgress({ sent: confirmed, total: file.size })
    }
    return await api<Entry>('POST', `/uploads/${up.id}/complete`)
  } catch (e) {
    // Keep the session when paused or after connection problems so the upload
    // can resume; otherwise give the reserved quota back now, not at expiry (24 h).
    const paused = signal.aborted && signal.reason === 'pause'
    if (!paused && !retryable(e)) await api('DELETE', `/uploads/${up.id}`).catch(() => {})
    throw e
  }
}
