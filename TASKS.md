# Görevler

Durum: `[x]` bitti · `[~]` kısmen · `[ ]` yapılmadı. Ayrıntılı kapsam yol haritasındadır.

## M0 — Foundation & Architecture

- [x] SFree incelemesi ve fork/temiz çekirdek kararı → DECISIONS D-001
- [x] Lisans/attribution: SFree'den kod alınmadı; ileride alınırsa `THIRD_PARTY_NOTICES.md` eklenecek
- [x] Gereksiz S3/Telegram/MinIO/bucket bileşenleri → hiç taşınmadı
- [x] Go backend + React frontend + MongoDB Docker Compose yapısı
- [x] MongoDB single-node replica set otomatik başlatma (Compose healthcheck)
- [x] Unit (`make test-unit`), integration (`make test`), E2E (`make e2e`) altyapısı + GitHub Actions
- [x] Hata enjekte edilebilen FakeDrive
- [x] OpenAPI sözleşmesi + route/spec contract testi + Redocly lint
- [x] ARCHITECTURE.md, DECISIONS.md, TASKS.md

## M1 — Identity & Multi-User

- [x] Setup token ile atomik ilk Owner (unique partial index) → D-006
- [x] Kayıt varsayılan kapalı; Owner açıp kapatabilir
- [x] USER rolü, login/logout, Argon2id, HttpOnly session cookie
- [x] CSRF (`http.CrossOriginProtection` + SameSite), login/setup/register rate limit
- [x] Klasör sahipliği ve yetkilendirme (dosyalar M2'de aynı modeli kullanacak)
- [x] Owner: kullanıcı listeleme, devre dışı bırakma (oturumları düşürür), kota değiştirme
- [x] Atomik kişisel kota (`used + reserved + incoming`) store fonksiyonları; UI'da "mantıksal limit" açıklaması
- [x] Testler: eşzamanlı setup, kapalı kayıt, ID tahminiyle erişim, kendi kotasını değiştirme, paralel rezervasyon, devre dışı oturum

## M2 — Encrypted Storage Engine

- [x] Google OAuth (`drive.file`), şifreli refresh token, otomatik yenileme → D-007
- [x] Google Cloud projesi: Drive API, onay ekranı (External, Testing), Web OAuth istemcisi
- [x] 64 MiB chunk / 1 MiB AES-256-GCM segment formatı, dosya başına DEK + master key (HKDF)
- [x] Sunucuda streaming şifreleme (bellek ≈ bir segment + 16 MiB upload tamponu), Google resumable upload, istemci retry
- [x] Chunk boyutu, SHA-256 ve AEAD doğrulaması; versioned manifest; doğrulamalı tam indirme
- [x] Yarım upload durumu Mongo'da; idempotent GC; tombstone
- [x] Kurtarma export'u (master key + metadata, owner parolası ile)
- [x] Testler: 0 B / 1 B / 1 MiB / 64 MiB / 65 MiB, bozulma, bağlantı kopması, tekrar gönderim, restart, eksik chunk, yanlış anahtar
- [x] Gerçek hesapla deneme (2026-11-06): 0 B, 12 B, 70 MiB yüklendi, SHA-256 eşleşti; silme + GC + revoke doğrulandı, iz kalmadı
- [ ] OAuth uygulamasını yayınlamak (Testing modunda refresh token 7 gün): HTTPS alan adı + gizlilik sayfası gerekiyor → M3 custom domain ile
- [ ] İndirme hızı ~0,85 MB/s (Pi üzerinden): chunk'ları paralel/önden çekmek → M3 Range işiyle birlikte
- [ ] Drive'a yüklenip DB'ye yazılamamış yetim nesneler için klasör taraması → M4 orphan cleanup

## M3 — Smart Pool & Public Sharing

- [x] Sınırsız Drive hesabı, arka planda kota önbelleği (5 dk), Google kullanımı ile Pinakes kullanımı ayrı → D-009
- [x] Atomik fiziksel kapasite rezervasyonu + headroom; projected fill ratio yerleşimi
- [x] Hesap başına sınırlı paralel upload, rate limit'te üstel backoff
- [x] Durumlar: ACTIVE, FULL, THROTTLED, AUTH_REQUIRED, DISABLED; sorunlu hesap yeni yüklemeleri engellemez, okunamayan dosyalar gizlenmez
- [x] Drive giriş bilgileri kasası (opsiyonel, şifreli, yalnız Owner, parola ile görüntüleme, audit) → D-010
- [x] Public paylaşım: slug, parola, son kullanma, indirme limiti, iptal/listeleme, backend stream, Range ve seçici segment okuma, rate limit, güvenli header'lar, audit
- [x] Domain opsiyonel, üç bağımsız URL, internete açılma varsayılan kapalı → D-008; `docs/GOOGLE_OAUTH_SETUP.md`
- [x] Testler: 15/100 GB yerleşim, eşzamanlı rezervasyon, dolan hesaptan devam, throttle, Range eşitliği, iptal/süresi dolmuş link, yanlış parola, eşzamanlı indirme limiti, kasa düz metin kontrolü
- [x] E2E (FakeDrive): UI'dan upload, indirme, Range, parolalı ve limitli paylaşım, anonim ziyaretçi
- [ ] OAuth token yenileme ve yeniden bağlanma için otomatik test (sahte OAuth sunucusu): şu an elle doğrulandı, reconnect yolu e-postayla eşleşiyor
- [ ] HTTPS/custom domain (`pinakes.example.com`) ve Cloudflare Access: opsiyonel, operatör kararı bekliyor
- [ ] İndirmelerde bir sonraki chunk'ı önden çekme (Pi üzerinden ~0,85 MB/s ölçüldü)

## M4 — Lifecycle, Recovery & Stable Release

- [ ] Rebalance/drain, restart-safe job'lar, copy → verify → commit → delete
- [ ] Metadata backup/restore, master key recovery, format sürümleme, migration/rollback
- [x] Şifreli kurtarma paketinden gerçek restore (DB + veri dizini kaybı): otomatik test ve Pi tatbikatı; `docs/RECOVERY.md` → D-012
- [x] MongoDB kimlik doğrulaması (keyFile + kullanıcı), secrets yönetimi, mevcut kurulum için geçiş → D-013
- [ ] Raspberry Pi 5 arm64 imajı, secrets, Cloudflare Tunnel, tasarım sistemi, sayfalar
