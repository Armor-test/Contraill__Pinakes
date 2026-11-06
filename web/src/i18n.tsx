// Context, hook and dictionaries live together; fast refresh just reloads this file.
/* eslint-disable react-refresh/only-export-components */
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

const en = {
  loading: 'Loading…',
  logout: 'Sign out',
  'nav.storage': 'Storage',
  'nav.admin': 'Admin',
  'nav.overview': 'Overview',
  'nav.files': 'Files',
  'nav.pool': 'Storage pool',
  'nav.users': 'Users',
  'nav.settings': 'Settings',

  'auth.setup': 'Initial setup',
  'auth.login': 'Sign in',
  'auth.register': 'Create account',
  'auth.setupHint': 'The setup token is printed in the server logs (setup_token).',
  'auth.setupToken': 'Setup token',
  'auth.username': 'Username',
  'auth.password': 'Password',
  'auth.toRegister': 'No account? Create one',
  'auth.toLogin': 'Back to sign in',

  'overview.sub': 'Your storage and the Drive accounts behind it.',
  'overview.quota': 'Your quota',
  'stat.used': 'Used',
  'stat.of': 'of {total}',
  'stat.inFlight': 'In flight',
  'stat.uploads': 'reserved by uploads',
  'stat.poolFree': 'Pool free',
  'stat.acrossDrives': 'across {n} drives',
  'stat.drives': 'Drives',
  'stat.active': '{n} active',

  'files.root': 'My files',
  'files.sub': 'Files are encrypted on this server before they reach Google Drive.',
  'files.quotaNote': 'Your quota is a logical limit; it does not reserve physical space on Drive.',
  'files.newFolder': 'New folder name',
  'files.createFolder': 'Create folder',
  'files.upload': 'Upload files',
  'files.name': 'Name',
  'files.size': 'Size',
  'files.added': 'Added',
  'files.empty': 'This folder is empty. Upload files or create a folder.',
  'files.download': 'Download {name}',
  'files.delete': 'Delete {name}',
  'files.deleteConfirm': 'Delete {name}? This cannot be undone.',
  'files.drop': 'Drop files to upload them here',
  'files.cancel': 'Cancel',
  'files.failed': 'Failed: {reason}',
  'files.done': 'Uploaded',

  'pool.sub': 'Google Drive accounts that hold the encrypted chunks.',
  'pool.connect': 'Connect Google Drive',
  'pool.empty': 'No Drive is connected yet. Connect a Google account to start storing files.',
  'pool.connected': 'Drive connected.',
  'pool.denied': 'Google access was not granted, so no Drive was connected.',
  'pool.failed': 'Connecting the Drive failed. Try again.',
  'pool.localhost': 'Google only redirects to https or http://localhost. Until HTTPS is set up, open Pinakes through an SSH tunnel (ssh -L 8080:localhost:8080 <server>) at http://localhost:8080 to connect a Drive.',
  'pool.legendPinakes': 'Pinakes data',
  'pool.legendForeign': 'Other data on the account',
  'pool.legendFree': 'Free',
  'pool.pinakes': 'PNK',
  'pool.total': 'ALL',
  'pool.objects': '{n} objects',
  'pool.unlimited': 'no limit reported',
  'pool.disconnect': 'Disconnect {email}',
  'pool.disconnectShort': 'Disconnect',
  'pool.disconnectConfirm': 'Disconnect {email}? Pinakes revokes its access and removes its empty folder.',
  'pool.holdsData': 'Holds Pinakes data, so it cannot be disconnected yet.',
  'status.ACTIVE': 'active',
  'status.AUTH_REQUIRED': 'sign-in required',
  'status.DISABLED': 'disabled',

  'users.sub': 'Accounts on this server.',
  'users.note': 'Quotas are logical limits; their total may exceed the free space actually available in the pool.',
  'users.user': 'User',
  'users.usage': 'Usage',
  'users.quota': 'Quota (GiB)',
  'users.status': 'Status',
  'users.owner': 'owner',
  'users.active': 'active',
  'users.disabled': 'disabled',
  'users.quotaFor': 'Quota for {name} (GiB)',
  'users.enabledFor': '{name} can sign in',

  'settings.sub': 'Preferences for you and this server.',
  'settings.language': 'Language',
  'settings.instance': 'Server',
  'settings.registration': 'Allow new users to register',
  'settings.recovery': 'Recovery bundle',
  'settings.recoveryNote': 'Contains the master key and all file metadata. With it, anyone who can reach your Drives can read your files. Keep it offline, apart from the server.',
  'settings.recoveryPassword': 'Your password',
  'settings.recoveryDownload': 'Download recovery bundle',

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
  'err.quota_exceeded': 'This upload does not fit in your quota.',
  'err.no_drive': 'No Drive account is connected. The owner needs to connect one first.',
  'err.drive_full': 'The Drive account is full.',
  'err.drive_rate_limited': 'Google is limiting requests right now. Try again in a minute.',
  'err.drive_auth_required': 'A Drive account needs to be connected again.',
  'err.drive_not_configured': 'Google OAuth is not configured on this server.',
  'err.drive_in_use': 'This Drive still holds Pinakes data.',
  'err.checksum_mismatch': 'A part of the file was damaged in transit. Upload it again.',
  'err.chunk_size_mismatch': 'The upload was interrupted. Upload it again.',
  'err.upload_incomplete': 'Some parts of the upload are missing.',
  'err.unknown': 'Error: {code}',
  'err.network': 'Could not reach the server.',
}

export type Key = keyof typeof en
export const isKey = (k: string): k is Key => k in en

const tr: Record<Key, string> = {
  loading: 'Yükleniyor…',
  logout: 'Çıkış',
  'nav.storage': 'Depolama',
  'nav.admin': 'Yönetim',
  'nav.overview': 'Genel bakış',
  'nav.files': 'Dosyalar',
  'nav.pool': 'Depolama havuzu',
  'nav.users': 'Kullanıcılar',
  'nav.settings': 'Ayarlar',

  'auth.setup': 'İlk kurulum',
  'auth.login': 'Giriş',
  'auth.register': 'Kayıt ol',
  'auth.setupHint': 'Kurulum anahtarı sunucu loglarında yazar (setup_token).',
  'auth.setupToken': 'Kurulum anahtarı',
  'auth.username': 'Kullanıcı adı',
  'auth.password': 'Parola',
  'auth.toRegister': 'Hesabın yok mu? Kayıt ol',
  'auth.toLogin': 'Girişe dön',

  'overview.sub': 'Depolama alanın ve arkasındaki Drive hesapları.',
  'overview.quota': 'Kotan',
  'stat.used': 'Kullanılan',
  'stat.of': '/ {total}',
  'stat.inFlight': 'Yükleniyor',
  'stat.uploads': 'yüklemeler için ayrıldı',
  'stat.poolFree': 'Havuzda boş',
  'stat.acrossDrives': '{n} Drive üzerinde',
  'stat.drives': "Drive'lar",
  'stat.active': '{n} aktif',

  'files.root': 'Dosyalarım',
  'files.sub': "Dosyalar Google Drive'a ulaşmadan önce bu sunucuda şifrelenir.",
  'files.quotaNote': "Kota kişisel bir mantıksal limittir; Drive'da sizin için fiziksel alan ayırmaz.",
  'files.newFolder': 'Yeni klasör adı',
  'files.createFolder': 'Klasör oluştur',
  'files.upload': 'Dosya yükle',
  'files.name': 'Ad',
  'files.size': 'Boyut',
  'files.added': 'Eklendi',
  'files.empty': 'Bu klasör boş. Dosya yükleyin ya da klasör oluşturun.',
  'files.download': '{name} indir',
  'files.delete': '{name} sil',
  'files.deleteConfirm': '{name} silinsin mi? Bu işlem geri alınamaz.',
  'files.drop': 'Buraya yüklemek için dosyaları bırakın',
  'files.cancel': 'İptal',
  'files.failed': 'Başarısız: {reason}',
  'files.done': 'Yüklendi',

  'pool.sub': 'Şifreli chunk’ları tutan Google Drive hesapları.',
  'pool.connect': 'Google Drive bağla',
  'pool.empty': 'Henüz bağlı Drive yok. Dosya saklamaya başlamak için bir Google hesabı bağlayın.',
  'pool.connected': 'Drive bağlandı.',
  'pool.denied': 'Google erişimi verilmediği için Drive bağlanmadı.',
  'pool.failed': 'Drive bağlanamadı. Tekrar deneyin.',
  'pool.localhost': "Google yalnız https veya http://localhost adresine geri döner. HTTPS kurulana kadar Drive bağlamak için Pinakes'i SSH tüneliyle (ssh -L 8080:localhost:8080 <sunucu>) http://localhost:8080 üzerinden açın.",
  'pool.legendPinakes': 'Pinakes verisi',
  'pool.legendForeign': 'Hesaptaki diğer veriler',
  'pool.legendFree': 'Boş',
  'pool.pinakes': 'PNK',
  'pool.total': 'TÜM',
  'pool.objects': '{n} nesne',
  'pool.unlimited': 'limit bildirilmedi',
  'pool.disconnect': '{email} bağlantısını kes',
  'pool.disconnectShort': 'Bağlantıyı kes',
  'pool.disconnectConfirm': '{email} bağlantısı kesilsin mi? Pinakes erişimini iptal eder ve boş klasörünü siler.',
  'pool.holdsData': 'Pinakes verisi tuttuğu için henüz bağlantısı kesilemez.',
  'status.ACTIVE': 'aktif',
  'status.AUTH_REQUIRED': 'yeniden giriş gerekli',
  'status.DISABLED': 'devre dışı',

  'users.sub': 'Bu sunucudaki hesaplar.',
  'users.note': 'Kota mantıksal bir limittir; toplam kotalar havuzdaki gerçek boş alanı aşabilir.',
  'users.user': 'Kullanıcı',
  'users.usage': 'Kullanım',
  'users.quota': 'Kota (GiB)',
  'users.status': 'Durum',
  'users.owner': 'owner',
  'users.active': 'aktif',
  'users.disabled': 'devre dışı',
  'users.quotaFor': '{name} kotası (GiB)',
  'users.enabledFor': '{name} giriş yapabilir',

  'settings.sub': 'Sana ve bu sunucuya ait tercihler.',
  'settings.language': 'Dil',
  'settings.instance': 'Sunucu',
  'settings.registration': 'Yeni kullanıcı kaydına izin ver',
  'settings.recovery': 'Kurtarma paketi',
  'settings.recoveryNote': "Master key'i ve tüm dosya metadata'sını içerir. Buna sahip olan ve Drive'larınıza erişebilen herkes dosyalarınızı okuyabilir. Sunucudan ayrı, çevrimdışı saklayın.",
  'settings.recoveryPassword': 'Parolanız',
  'settings.recoveryDownload': 'Kurtarma paketini indir',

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
  'err.quota_exceeded': 'Bu yükleme kotanıza sığmıyor.',
  'err.no_drive': 'Bağlı Drive hesabı yok. Önce owner bir hesap bağlamalı.',
  'err.drive_full': 'Drive hesabı dolu.',
  'err.drive_rate_limited': 'Google şu an istekleri sınırlıyor. Bir dakika sonra tekrar deneyin.',
  'err.drive_auth_required': 'Bir Drive hesabının yeniden bağlanması gerekiyor.',
  'err.drive_not_configured': 'Bu sunucuda Google OAuth yapılandırılmamış.',
  'err.drive_in_use': 'Bu Drive hâlâ Pinakes verisi tutuyor.',
  'err.checksum_mismatch': 'Dosyanın bir parçası aktarımda bozuldu. Tekrar yükleyin.',
  'err.chunk_size_mismatch': 'Yükleme yarıda kesildi. Tekrar yükleyin.',
  'err.upload_incomplete': 'Yüklemenin bazı parçaları eksik.',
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
