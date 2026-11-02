export type User = {
  id: string
  username: string
  role: 'OWNER' | 'USER'
  disabled: boolean
  quotaBytes: number
  usedBytes: number
  reservedBytes: number
}
export type Entry = { id: string; name: string; kind: 'file' | 'folder'; size: number; parentId: string | null }
export type Instance = { setupRequired: boolean; registrationOpen: boolean }

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string) {
    super(code)
    this.status = status
    this.code = code
  }
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch('/api/v1' + path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(res.status, data.error ?? 'unknown')
  return data as T
}

const messages: Record<string, string> = {
  invalid_credentials: 'Kullanıcı adı veya parola hatalı.',
  invalid_credentials_format: 'Kullanıcı adı 3–32 karakter (a-z, 0-9, . _ -), parola en az 10 karakter olmalı.',
  invalid_setup_token: 'Kurulum anahtarı geçersiz.',
  owner_exists: 'Kurulum zaten tamamlanmış.',
  username_taken: 'Bu kullanıcı adı alınmış.',
  registration_closed: 'Kayıtlar kapalı.',
  account_disabled: 'Hesap devre dışı.',
  rate_limited: 'Çok fazla deneme. Biraz sonra tekrar deneyin.',
  name_taken: 'Bu klasörde aynı isimde bir öğe var.',
  folder_not_empty: 'Klasör boş değil.',
  invalid_name: 'Geçersiz isim.',
  cannot_disable_self: 'Kendi hesabınızı devre dışı bırakamazsınız.',
}

export function errorText(e: unknown): string {
  return e instanceof ApiError ? (messages[e.code] ?? `Hata: ${e.code}`) : 'Sunucuya ulaşılamadı.'
}

export function formatBytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}
