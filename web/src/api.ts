import { isKey, type T } from './i18n'

export type User = {
  id: string
  username: string
  email?: string
  role: 'OWNER' | 'USER'
  disabled: boolean
  quotaBytes: number
  usedBytes: number
  reservedBytes: number
}
export type Entry = {
  id: string
  name: string
  kind: 'file' | 'folder'
  size: number
  parentId: string | null
  createdAt: string
  available?: boolean
}
export type DriveAccount = {
  id: string
  email: string
  displayName?: string
  auth: 'OK' | 'AUTH_REQUIRED'
  storage: 'ACTIVE' | 'FULL' | 'DRAINING' | 'DISABLED'
  status: 'HEALTHY' | 'AUTH_REQUIRED' | 'UNAVAILABLE' | 'RATE_LIMITED' | 'STORAGE_FULL' | 'DRAINING' | 'DISABLED'
  lastApiSuccessAt?: string
  lastTokenRefreshAt?: string
  lastError?: string
  lastErrorAt?: string
  reservedBytes: number
  hasCredentials: boolean
  objects: number
  storedBytes: number
  quotaLimit: number
  quotaUsage: number
  quotaCheckedAt: string
}
export type Instance = { firstRun: boolean; registrationOpen: boolean; publicSharing: boolean; shareBaseUrl: string }
export type Share = {
  id: string
  slug: string
  fileId: string
  fileName: string
  hasPassword: boolean
  expiresAt: string | null
  maxDownloads: number
  downloads: number
  createdAt: string
}
export type AuditEvent = { id: string; at: string; actor: string; action: string; target: string; ip: string; detail?: string }

export const shareUrl = (base: string, slug: string) => `${base || location.origin}/s/${slug}`

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string) {
    super(code)
    this.status = status
    this.code = code
  }
}

export async function api<T>(method: string, path: string, body?: unknown, headers?: Record<string, string>): Promise<T> {
  const res = await fetch('/api/v1' + path, {
    method,
    headers: { ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(res.status, data.error ?? 'unknown')
  return data as T
}

export function errorText(e: unknown, t: T): string {
  if (!(e instanceof ApiError)) return t('err.network')
  const key = `err.${e.code}`
  return isKey(key) ? t(key) : t('err.unknown', { code: e.code })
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

/** Quotas below zero mean "unlimited" (the Owner's default). */
export const unlimited = (quota: number) => quota < 0
