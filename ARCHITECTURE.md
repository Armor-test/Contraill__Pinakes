# Pinakes — Mimari

Pinakes, birden çok Google Drive hesabını tek bir şifreli depolama havuzu gibi kullanan, kendi sunucunda çalışan çok kullanıcılı bir uygulamadır.

```
 Tarayıcı (React SPA)
        │  HTTPS, HttpOnly session cookie
        ▼
 ┌───────────────────────── Go backend (tek binary) ─────────────────────────┐
 │ api        HTTP, auth, CSRF, rate limit, doğrulama, JSON                   │
 │   │                                                                        │
 │ service    users · files/folders · uploads · shares · pool · jobs (M1–M4)  │
 │   │                                                                        │
 │ storage    chunk formatı · AES-256-GCM segmentler · DEK/master key ·       │
 │   core     manifest · yeniden birleştirme · range okuma (M2–M3)            │
 │   │                         │                                              │
 │ store (MongoDB)        drive.Provider                                      │
 │ metadata, oturum,      ├─ GoogleDrive (M2, OAuth drive.file)               │
 │ kota, manifest, job    └─ FakeDrive  (testler, hata enjeksiyonu)           │
 └────────────────────────────────────────────────────────────────────────────┘
        │                                   │
   MongoDB 8 (single-node replica set)   Google Drive hesapları
```

## Dizinler

| Yol | İçerik |
|---|---|
| `backend/cmd/pinakes` | Giriş noktası: config → Mongo → HTTP sunucu, graceful shutdown |
| `backend/internal/api` | HTTP katmanı. Tüm route'lar `Server.Routes()` içinde; her biri `api/openapi.yaml`'da olmak zorunda (contract test) |
| `backend/internal/store` | Mongo bağlantısı (replica set zorunlu) ve repository'ler |
| `backend/internal/drive` | `Provider` arayüzü, provider-bağımsız hata türleri, `FakeDrive` |
| `backend/internal/config` | Ortam değişkenleri (`PINAKES_*`) |
| `backend/api/openapi.yaml` | API sözleşmesi. `x-milestone` işaretli operasyonlar henüz uygulanmadı |
| `web/` | React + Vite + TypeScript SPA, Playwright E2E (`web/e2e`) |

## Sorumluluk sınırları

**drive.Provider** yalnız opak, zaten şifrelenmiş blob'ları saklar: yükle, indir, sil, kota. Dosya, kullanıcı, chunk veya anahtar kavramlarını bilmez. Hatalarını `ErrNotFound`, `ErrQuotaExceeded`, `ErrRateLimited` ve `ErrAuth` türlerine çevirir. Pool bu türlere bakarak hesap durumunu (FULL, THROTTLED, AUTH_REQUIRED) belirler.

**Storage core (M2)** düz metin akışını chunk'lara böler, şifreler, doğrular ve manifest üretir. Okumada aynı işi tersine yapar. Hangi Drive hesabına yazılacağına karar vermez; bunu pool'a sorar. Kota kontrolü ve yetkilendirme de bu katmanın işi değildir.

**Service katmanı** yetkilendirmeyi (sahiplik), kullanıcı kotasını (`used + reserved + incoming`, atomik), fiziksel kapasite rezervasyonunu ve dosya durum geçişlerini (UPLOADING → COMPLETE → TOMBSTONED) yönetir. COMPLETE durumuna ancak bütün chunk'lar doğrulandıktan sonra geçilir.

**api** frontend'e güvenmez. Her istek backend'de yetkilendirilir. Public link istekleri de her seferinde ayrıca kontrol edilir.

**MongoDB** tek doğruluk kaynağıdır (metadata, manifest, oturum, job durumu). Replica set şarttır, çünkü kota rezervasyonu ve manifest commit işlemleri çok belgeli transaction ister. `store.Connect` replica set değilse başlamayı reddeder.

## Depolama formatı (M2'de kesinleşecek, DECISIONS.md'ye yazılmadan değişmez)

- Dosya 64 MiB'lık **logical chunk**'lara bölünür. Her chunk Drive'da ayrı bir nesne olarak durur.
- Her chunk 1 MiB'lık **segment**'lere ayrılır ve her segment AES-256-GCM ile ayrı ayrı şifrelenir. Range okuma bu sayede yalnız ilgili segmentleri çözer.
- Dosya başına rastgele bir **DEK** üretilir ve master key ile sarılır. Header'da format sürümü, chunk index'i ve logical offset bulunur. Bunlar AEAD'e associated data olarak bağlanır, böylece chunk'lar yer değiştirse ya da başka bir dosyaya taşınsa tespit edilir.
- Bellek kullanımı dosya boyutundan bağımsızdır: en fazla bir chunk kadar arabellek tutulur (Raspberry Pi hedefi).

## Test katmanları

| Katman | Komut | Ne çalışır |
|---|---|---|
| Unit | `make test-unit` | Go testleri (Docker gerekmez; Mongo testleri atlanır) |
| Integration | `make test` | Container içinde: gofmt/vet, Go testleri + gerçek Mongo replica set (`PINAKES_REQUIRE_MONGO=1` atlamayı hataya çevirir), web lint/build, OpenAPI lint |
| E2E | `make e2e` | Playwright container'ı, geçici `pinakes-e2e` yığınının `app` servisine karşı |
| CI | `.github/workflows/ci.yml` | `make test` + `make e2e` |
| Yerel + uzak DB | `make test-remote-db REMOTE=<host>` | Go testleri yerelde, Mongo uzak makinede (SSH tüneli) |
| Uzak E2E | `make e2e-remote REMOTE=<host>` | Geçici yığın uzakta, Playwright yerelde |

Testler varsayılan olarak Google'a hiç gitmez; Drive davranışı `FakeDrive` ile test edilir.
