// Context, hook and dictionaries live together; fast refresh just reloads this file.
/* eslint-disable react-refresh/only-export-components */
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

const en = {
  loading: 'Loading…',
  'tab.files': 'Files',
  'tab.users': 'Users',
  'tab.settings': 'Settings',
  logout: 'Sign out',

  'auth.setup': 'Initial setup',
  'auth.login': 'Sign in',
  'auth.register': 'Create account',
  'auth.setupHint': 'The setup token is printed in the server logs (setup_token).',
  'auth.setupToken': 'Setup token',
  'auth.username': 'Username',
  'auth.password': 'Password',
  'auth.toRegister': 'No account? Create one',
  'auth.toLogin': 'Back to sign in',

  'files.root': 'My files',
  'files.quotaLabel': 'Quota usage',
  'files.quotaNote': 'Your quota is a logical limit; it does not reserve physical space on Drive.',
  'files.location': 'Location',
  'files.newFolder': 'New folder name',
  'files.createFolder': 'Create folder',
  'files.empty': 'This folder is empty.',
  'files.delete': 'Delete',
  'files.deleteNamed': 'Delete {name}',

  'users.title': 'Users',
  'users.note': 'Quotas are logical limits; their total may exceed the free space actually available in the pool.',
  'users.user': 'User',
  'users.usage': 'Usage',
  'users.quota': 'Quota (GiB)',
  'users.status': 'Status',
  'users.owner': '(owner)',
  'users.active': 'active',
  'users.disabled': 'disabled',
  'users.quotaFor': 'Quota for {name} (GiB)',

  'settings.title': 'Settings',
  'settings.language': 'Language',
  'settings.instance': 'Instance',
  'settings.registration': 'Allow new users to register',

  'err.invalid_credentials': 'Wrong username or password.',
  'err.invalid_credentials_format': 'Username must be 3–32 characters (a-z, 0-9, . _ -) and the password at least 10 characters.',
  'err.invalid_setup_token': 'Invalid setup token.',
  'err.owner_exists': 'Setup has already been completed.',
  'err.username_taken': 'This username is taken.',
  'err.registration_closed': 'Registration is closed.',
  'err.account_disabled': 'This account is disabled.',
  'err.rate_limited': 'Too many attempts. Try again later.',
  'err.name_taken': 'An item with this name already exists here.',
  'err.folder_not_empty': 'The folder is not empty.',
  'err.invalid_name': 'Invalid name.',
  'err.cannot_disable_self': 'You cannot disable your own account.',
  'err.unknown': 'Error: {code}',
  'err.network': 'Could not reach the server.',
}

export type Key = keyof typeof en
export const isKey = (k: string): k is Key => k in en

const tr: Record<Key, string> = {
  loading: 'Yükleniyor…',
  'tab.files': 'Dosyalar',
  'tab.users': 'Kullanıcılar',
  'tab.settings': 'Ayarlar',
  logout: 'Çıkış',

  'auth.setup': 'İlk kurulum',
  'auth.login': 'Giriş',
  'auth.register': 'Kayıt ol',
  'auth.setupHint': 'Kurulum anahtarı sunucu loglarında yazar (setup_token).',
  'auth.setupToken': 'Kurulum anahtarı',
  'auth.username': 'Kullanıcı adı',
  'auth.password': 'Parola',
  'auth.toRegister': 'Hesabın yok mu? Kayıt ol',
  'auth.toLogin': 'Girişe dön',

  'files.root': 'Dosyalarım',
  'files.quotaLabel': 'Kota kullanımı',
  'files.quotaNote': "Kota kişisel bir mantıksal limittir; Drive'da sizin için fiziksel alan ayırmaz.",
  'files.location': 'Konum',
  'files.newFolder': 'Yeni klasör adı',
  'files.createFolder': 'Klasör oluştur',
  'files.empty': 'Bu klasör boş.',
  'files.delete': 'Sil',
  'files.deleteNamed': '{name} sil',

  'users.title': 'Kullanıcılar',
  'users.note': 'Kota mantıksal bir limittir; toplam kotalar havuzdaki gerçek boş alanı aşabilir.',
  'users.user': 'Kullanıcı',
  'users.usage': 'Kullanım',
  'users.quota': 'Kota (GiB)',
  'users.status': 'Durum',
  'users.owner': '(owner)',
  'users.active': 'aktif',
  'users.disabled': 'devre dışı',
  'users.quotaFor': '{name} kotası (GiB)',

  'settings.title': 'Ayarlar',
  'settings.language': 'Dil',
  'settings.instance': 'Sunucu',
  'settings.registration': 'Yeni kullanıcı kaydına izin ver',

  'err.invalid_credentials': 'Kullanıcı adı veya parola hatalı.',
  'err.invalid_credentials_format': 'Kullanıcı adı 3–32 karakter (a-z, 0-9, . _ -), parola en az 10 karakter olmalı.',
  'err.invalid_setup_token': 'Kurulum anahtarı geçersiz.',
  'err.owner_exists': 'Kurulum zaten tamamlanmış.',
  'err.username_taken': 'Bu kullanıcı adı alınmış.',
  'err.registration_closed': 'Kayıtlar kapalı.',
  'err.account_disabled': 'Hesap devre dışı.',
  'err.rate_limited': 'Çok fazla deneme. Biraz sonra tekrar deneyin.',
  'err.name_taken': 'Bu klasörde aynı isimde bir öğe var.',
  'err.folder_not_empty': 'Klasör boş değil.',
  'err.invalid_name': 'Geçersiz isim.',
  'err.cannot_disable_self': 'Kendi hesabınızı devre dışı bırakamazsınız.',
  'err.unknown': 'Hata: {code}',
  'err.network': 'Sunucuya ulaşılamadı.',
}

export const languages = { en: 'English', tr: 'Türkçe' } as const
export type Lang = keyof typeof languages
const dicts: Record<Lang, Record<Key, string>> = { en, tr }

export type T = (key: Key, vars?: Record<string, string>) => string

const storageKey = 'pinakes.lang'

function initialLang(): Lang {
  try {
    const saved = localStorage.getItem(storageKey)
    if (saved && saved in languages) return saved as Lang
  } catch {
    // storage unavailable (private mode); fall back to English
  }
  return 'en'
}

const I18n = createContext<{ lang: Lang; setLang: (l: Lang) => void; t: T } | null>(null)

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(initialLang)

  useEffect(() => {
    document.documentElement.lang = lang
  }, [lang])

  // t is stable per language, so components can list it as an effect dependency.
  const value = useMemo(() => {
    const t: T = (key, vars) => dicts[lang][key].replace(/\{(\w+)\}/g, (_, v: string) => vars?.[v] ?? '')
    const setLang = (l: Lang) => {
      setLangState(l)
      try {
        localStorage.setItem(storageKey, l)
      } catch {
        // preference just won't persist
      }
    }
    return { lang, setLang, t }
  }, [lang])

  return <I18n.Provider value={value}>{children}</I18n.Provider>
}

export function useI18n() {
  const ctx = useContext(I18n)
  if (!ctx) throw new Error('useI18n outside I18nProvider')
  return ctx
}
