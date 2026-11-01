# Mimari Kararlar

Her karar: bağlam → karar → sonuç. Depolama formatını etkileyen bir değişiklik buraya yazılmadan yapılmaz.

## D-001 — SFree fork'u yerine temiz Pinakes çekirdeği (2026-11-01)

**Bağlam.** [SFree](https://github.com/siberianbearofficial/sfree) (MIT, © 2025 Aleksei Orlov) incelendi. Go tarafı yaklaşık 30k satır: Gin, JWT, GitHub OAuth, S3 SigV4 uyumluluğu, Telegram ve S3 kaynakları, bucket/grant modeli, mongo-driver v1.

| Pinakes gereksinimi | SFree'deki durum |
|---|---|
| Kullanıcı OAuth'u ile `drive.file` | Service-account JSON (`option.WithCredentialsJSON`) |
| Chunk şifreleme (AES-GCM segment, DEK) | Yok; chunk'lar düz metin. `cryptoutil` yalnız kaynak kimlik bilgilerini, SHA-256(şifre) anahtarıyla şifreliyor |
| Sabit bellekli streaming | Her chunk `[]byte` olarak RAM'de (5 MiB) |
| Resumable upload, upload oturumu | Yok; tek istekte yükleme, hata olursa geri silme |
| Kota, rezervasyon, çok kullanıcı izolasyonu | Bucket grant modeli; kişisel kota ve fiziksel rezervasyon yok |
| Doluluk oranına göre yerleşim | Round-robin seçici |

**Karar.** Fork yapılmıyor. Pinakes çekirdeği sıfırdan ve küçük tutularak yazılıyor. SFree'den kod kopyalanmadı; yalnız fikir alındı (Drive `About.storageQuota` ile sağlık/kota yoklaması, yükleme hatasında failover ve temizlik). İleride SFree'den kod uyarlanırsa MIT bildirimi `THIRD_PARTY_NOTICES.md` dosyasına eklenecek.

**Sonuç.** S3, Telegram, MinIO, bucket ve SigV4 hiç taşınmadığı için "çıkarma" işi kalmadı. Bunun bedeli Drive istemcisini ve OAuth akışını M2'de kendimiz yazmak.

## D-002 — Teknoloji yığını (2026-11-01)

- **Backend:** Go 1.27, standart `net/http` (method + path pattern router). Framework yok. Mongo için `go.mongodb.org/mongo-driver/v2`. Yalnız gerektikçe eklenecek bağımlılıklar: `golang.org/x/crypto` (Argon2id), `google.golang.org/api` (Drive).
- **Frontend:** React 19 + Vite + TypeScript. Production'da Go binary'si derlenmiş SPA'yı (`PINAKES_WEB_DIR`) servis eder; tek container, tek port. Geliştirmede Vite `/api` isteklerini `:8080`'e proxy'ler.
- **İmaj:** Çok aşamalı Dockerfile, en sonda distroless/static nonroot. Tüm temel imajlar multi-arch (Raspberry Pi 5 / arm64 için M4'te `buildx` kullanılacak).

## D-003 — MongoDB single-node replica set (2026-11-01)

**Karar.** `mongo:8.0`, `--replSet rs0`. Compose healthcheck replica set'i ilk açılışta kendiliğinden başlatır ve yalnız node writable primary olunca healthy döner; app bu duruma bağımlıdır. Mongo portu host'a açılmaz; Compose ağı içinde erişim kontrolü (auth) yok.

**Neden.** Kota rezervasyonu ile manifest commit işlemleri çok belgeli transaction ister. `store.Connect` replica set olmayan bir sunucuyu reddeder.

**Sonuç.** Mongo Compose ağının dışına açılırsa keyFile ve kullanıcı auth'u eklenmeli (M4 secrets işi).

## D-004 — Drive soyutlaması ve FakeDrive (2026-11-01)

`drive.Provider` = Upload(boyut bildirimli) / Download / Delete / Quota. Hata türleri provider'dan bağımsız tanımlı. `FakeDrive` bellekte çalışır ve kota uygular. Testler için şu enjeksiyon kancaları var: `Fault` (operasyon bazlı hata), `FailUploadAfter` (aktarım ortasında bağlantı kopması), `Corrupt` (sessiz bozulma), `Remove` (dosyanın Drive arayüzünden elle silinmesi), `SetForeignUsage` (hesabı paylaşan Pinakes dışı veri).

Range/segment okuma ve resumable upload ihtiyaç doğunca (M2/M3) arayüze eklenecek. Bugün kullanılmayan metot eklenmedi.

## D-005 — Test stratejisi (2026-11-01)

- Mongo'ya bağlı testler `PINAKES_TEST_MONGO_URI` yoksa atlanır; `PINAKES_REQUIRE_MONGO=1` (CI ve `make test`) bu atlamayı hataya çevirir. Böylece "sessizce atlanan entegrasyon testi" riski CI'da ortadan kalkar.
- Her test kendi rastgele adlı veritabanını kullanır ve sonunda siler.
- Contract test: koddaki her route OpenAPI'de bulunmalı ve `x-milestone` işareti taşımamalı.
- Gerçek Google hesabıyla test yalnız elle ve geçici olarak yapılır; token revoke edilir, kayıt silinir (geliştirme kuralı 11).
