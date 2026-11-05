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

## D-006 — Kimlik, oturum ve yetki modeli (2026-11-02)

- **Tek Owner.** `users` koleksiyonunda `role=OWNER` için unique partial index (`single_owner`) var. Eşzamanlı setup istekleri yarışsa bile ancak biri kazanır, diğerleri `409 owner_exists` alır. Setup token `PINAKES_SETUP_TOKEN`'dan okunur; yoksa açılışta rastgele üretilip log'a yazılır.
- **Parola.** Argon2id, OWASP'ın asgari profili (m=19 MiB, t=2, p=1). Parametreler PHC hash'inin içinde saklanır, böylece sonradan yükseltilebilir. Bilinmeyen kullanıcı için de sahte bir doğrulama çalıştırılır ki süre farkından kullanıcı adı sızmasın.
- **Oturum.** Opak, 256 bit rastgele token; HttpOnly, Secure, SameSite=Lax cookie (`pinakes_session`). DB'de token'ın kendisi değil SHA-256'sı tutulur. Ömrü 14 gün, süresi geçenleri TTL index temizler. Kullanıcı her istekte yeniden doğrulanır; devre dışı bırakılan kullanıcının oturumları silinir ve sonraki isteği zaten 401 alır.
- **CSRF.** Go'nun `http.CrossOriginProtection`'ı (Sec-Fetch-Site/Origin kontrolü) ve SameSite=Lax birlikte kullanılıyor. Token tabanlı ayrı bir CSRF katmanı yok.
- **Rate limit.** Bellekte sabit pencere: IP başına ve kullanıcı adı başına 15 dakikada 10 deneme. Sınırı: süreç yeniden başlayınca sıfırlanır ve tek instance içindir. Proxy arkasında gerçek IP için `PINAKES_CLIENT_IP_HEADER` kullanılır (örn. `CF-Connecting-IP`).
- **Sahiplik.** Her entry sorgusu `ownerId` ile filtrelenir; başka kullanıcıya ait bir ID her zaman 404 döner. **Owner rolü başka kullanıcıların dosyalarına erişim vermez.**
- **Kota.** Tek belge üzerinde koşullu `$inc` ile yapılır: `used + reserved + n <= quota` sağlanmıyorsa güncelleme eşleşmez ve istek reddedilir. Transaction gerekmez ve paralel isteklerde aşım imkânsızdır. Kota mantıksal bir limittir; fiziksel kapasite rezervasyonu M3'te ayrıca yapılacak.
- **Klasör silme yarışı.** Üst klasörde `childCount` tutulur. Alt öğe eklenmeden önce sayaç artırılır, silme ise `DeleteOne({childCount: 0})` ile yapılır.

## D-007 — Depolama formatı v1 ve anahtar hiyerarşisi (2026-11-05)

**Chunk nesnesi** (`backend/internal/format`): `header(16) = "PNK1" | version | 3 B reserved | 8 B salt`, ardından en fazla 1 MiB'lık AES-256-GCM segmentleri gelir (her biri `ciphertext || 16 B tag`).

- Bir dosya 64 MiB'lık logical chunk'lara bölünür. Her chunk Drive'da tek bir nesnedir; boyutu `16 + n + 16·⌈n/1MiB⌉`.
- Nonce `salt(8) || segment index(4)` olarak kurulur. Salt her chunk yüklemesinde rastgele seçildiği için aynı chunk farklı içerikle yeniden denense bile nonce tekrar etmez.
- Her segmentin AAD'si `version | file ID | chunk index | segment index | final flag` alanlarından oluşur. Bu sayede segment sıralaması değiştirilirse, segment başka bir chunk'a ya da dosyaya taşınırsa veya chunk segment sınırından kesilirse tespit edilir (testlerde kanıtlandı).
- Boş dosya hiç chunk içermez.

**Anahtarlar** (`backend/internal/keys`): `PINAKES_DATA_DIR/master.key` dosyası ilk açılışta 0600 izniyle oluşturulur. Master key hiçbir veriyi doğrudan şifrelemez; HKDF-SHA256 ile her amaç için ayrı bir anahtar türetilir:

| Amaç | Ne şifrelenir | AAD |
|---|---|---|
| `pinakes/dek-wrap/v1` | Dosya başına rastgele DEK | file ID |
| `pinakes/oauth-token/v1` | Google OAuth token (JSON) | drive account ID |
| `pinakes/credential-vault/v1` | (M3) Drive giriş bilgileri | drive account ID |

Master key'in HMAC parmak izi DB'de saklanır. Sunucu farklı bir anahtarla başlatılırsa açılmayı reddeder, böylece iki anahtarla yazılmış karışık veri oluşamaz.

**Bütünlük.** Chunk'ın düz metninin SHA-256'sını istemci gönderir (`X-Chunk-SHA256`). Sunucu şifrelerken aynı akışta hash'i hesaplar ve uyuşmazsa Drive nesnesini siler. Manifest her chunk'ın hash'ini tutar; indirirken AEAD doğrulamasına ek olarak bu hash de kontrol edilir. Dosya ancak bütün chunk'lar kayıtlıysa COMPLETE olur (transaction içinde: entry + manifest + kota commit + session silme).

**Silme ve GC.** Dosya silindiğinde tombstone yazılır ve chunk'ları `garbage` kuyruğuna alınır; upload iptali ve süresi geçen upload'lar da aynı kuyruğu kullanır. GC kuyruğu idempotent biçimde boşaltır: Drive'da bulunamayan nesne silinmiş sayılır, başarısız silmeler sonraki turda yeniden denenir.

**Bilinen sınır.** Drive'a yüklenen ama DB kaydı oluşmadan süreç çökerse nesne yetim kalır. Bunu M4'teki orphan taraması (Drive klasörü ile DB'nin karşılaştırılması) temizleyecek.
