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

- [ ] Setup token ile atomik ilk Owner
- [ ] Kayıt varsayılan kapalı; Owner açıp kapatabilir
- [ ] USER rolü, login/logout, Argon2id, HttpOnly session cookie
- [ ] CSRF, login rate limit
- [ ] Dosya/klasör sahipliği ve yetkilendirme
- [ ] Owner: kullanıcı listeleme, devre dışı bırakma (oturumları düşürür), kota değiştirme
- [ ] Atomik kişisel kota (`used + reserved + incoming`), UI'da "mantıksal limit" açıklaması

## M2 — Encrypted Storage Engine

- [ ] Google OAuth (`drive.file`), şifreli refresh token, otomatik yenileme
- [ ] Google Cloud OAuth istemcisi (tarayıcıdan kurulacak)
- [ ] 64 MiB chunk / 1 MiB AES-256-GCM segment formatı, DEK + master key
- [ ] Streaming şifreleme, resumable upload, chunk retry
- [ ] SHA-256 + AEAD doğrulama, versioned manifest, tam indirme
- [ ] Yarım upload durumu, idempotent GC, tombstone
- [ ] Anahtar/OAuth/metadata kurtarma export'u

## M3 — Smart Pool & Public Sharing

- [ ] Çoklu Drive hesabı, kota önbelleği, atomik fiziksel rezervasyon, projected fill ratio
- [ ] Provider durumları: ACTIVE, FULL, THROTTLED, AUTH_REQUIRED, DISABLED
- [ ] Drive hesabı giriş bilgileri kasası (opsiyonel, şifreli, yalnız Owner, audit log)
- [ ] Public link: slug, parola, son kullanma, indirme limiti, Range, rate limit, audit

## M4 — Lifecycle, Recovery & Stable Release

- [ ] Rebalance/drain, restart-safe job'lar, copy → verify → commit → delete
- [ ] Metadata backup/restore, master key recovery, format sürümleme, migration/rollback
- [ ] Raspberry Pi 5 arm64 imajı, secrets, Cloudflare Tunnel, tasarım sistemi, sayfalar
