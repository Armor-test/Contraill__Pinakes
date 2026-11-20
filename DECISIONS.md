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

## D-008 — Domain opsiyonel, internete açılma varsayılan olarak kapalı (2026-11-09)

**Karar.** Tüm temel işlevler (çoklu Drive havuzu, kota, dosya aktarımı, paylaşım) domain, reverse proxy veya internete açık bir servis olmadan LAN ya da Tailscale üzerinde çalışır. Her kurulum kendi Google OAuth istemcisini getirir; kodda hiçbir varsayılan kimlik bilgisi yoktur (`docs/GOOGLE_OAUTH_SETUP.md`).

- Üç URL birbirinden bağımsızdır: `PINAKES_APP_URL`, `PINAKES_OAUTH_REDIRECT_URL` ve `PINAKES_SHARE_BASE_URL`. Hiçbiri DB'ye, chunk formatına, AAD'ye veya anahtarlara girmez. Google refresh token'ları redirect URI'ye değil istemciye bağlı olduğu için domain değişikliği yalnız bu ayarları ve OAuth istemcisindeki redirect listesini değiştirmek demektir.
- Drive bağlamak için varsayılan yol `localhost` SSH tünelidir, çünkü Google `http://` dönüşünü yalnız localhost'a kabul eder.
- Public paylaşım varsayılan olarak **kapalıdır** (`settings.publicSharing`). Açıldığında linkler, sunucuya erişilebilen her yerde (LAN/Tailscale) çalışır. İnternete açmak (Cloudflare Tunnel/Access) ayrı ve bilinçli bir operatör kararıdır; Pinakes kendisi hiçbir şeyi dışarı açmaz.
- İleride `pinakes.example.com` gibi bir alan adı eklendiğinde yalnız yönetim paneli Cloudflare Access arkasına alınabilir ve yalnız `/s/*` ile `/api/v1/public/*` yolları dışarı açılabilir; uygulama tarafında ek değişiklik gerekmez.

## D-009 — Havuz yerleşimi ve fiziksel rezervasyon (2026-11-09)

- **Yerleşim:** her chunk, `(Google kullanımı + henüz yansımamış yazımlar + rezervasyonlar + chunk) / limit` oranı en düşük olan hesaba gider (projected fill ratio). Limit bildirmeyen hesaplar boş sayılır.
- **Rezervasyon:** `ReserveOnDrive` tek belge üzerinde koşullu `$inc` yapar. Hesap ACTIVE ve throttle dışı olmalı, kalan alan da `256 MiB` headroom'u karşılamalıdır. Paralel upload'lar aynı boş alanı iki kez kullanamaz (testli). Rezervasyon chunk saklanınca `unaccountedBytes`'a dönüşür; bir sonraki kota okumasında Google'ın rakamına katılır ve sıfırlanır.
- **Durumlar:**
  - FULL: Google `storageQuotaExceeded` döndürdüğünde veya kota okuması headroom'u aştığında.
  - THROTTLED: rate limit sonrası üstel backoff (30 sn → 15 dk); türetilmiş bir durumdur.
  - AUTH_REQUIRED: token geçersiz.
  - DISABLED: owner yeni yüklemeleri durdurmuştur; veri okunmaya devam eder.

  Sorunlu hesaplar yalnız yeni yerleşimden çıkar. Okuma hiçbir zaman engellenmez. Okunamayan hesaptaki dosyalar gizlenmez, `available: false` olarak listelenir.
- **Eşzamanlılık:** hesap başına en fazla 2 eşzamanlı chunk upload'ı vardır (bellek ve Google rate limit dostu).
- **Upload istemcisi:** yeniden deneme yalnız geçici hatalarda yapılır (ağ, `drive_rate_limited`, 500/502/504). Sunucu bir sonraki denemede başka bir hesap seçer.
- Yeni bir hesap eklemek yalnız yeni yüklemelerin dağılımını değiştirir; mevcut chunk'lar taşınmaz (M4'teki rebalance hariç).

## D-010 — Paylaşım, Range okuma ve giriş bilgisi kasası (2026-11-09)

- **Range:** tek aralık desteklenir (`bytes=a-b`, `a-`, `-n`); çoklu aralık istekleri tam yanıtla karşılanır. Tam chunk'lar tek istekle çekilip SHA-256 ile doğrulanır. Kısmi chunk'larda yalnız header (salt) ve aralığı kapsayan segmentler Drive'dan istenir ve her biri AES-GCM ile doğrulanır.
- **İçerik yanıtları:** her zaman `attachment`, `Content-Security-Policy: sandbox` ve `nosniff` ile gönderilir; yüklenen HTML Pinakes origin'inde çalışamaz.
- **Paylaşım linki:**
  - Slug 10 karakter base62'dir (~59 bit) ve IP başına dakikada 300 istekle sınırlıdır.
  - Ölü linklerin hepsi aynı 404'ü döndürür (iptal, süre, dosya silindi, sahibi devre dışı, paylaşım kapalı); neden sızmaz.
  - Parola Argon2id ile saklanır. Kilit açma çerezi `HMAC(share-unlock key, shareID|exp)` olup yalnız o linkin yoluna kapsamlıdır ve 1 saat geçerlidir. Kilit açılmadan dosya adı ve boyutu gösterilmez.
  - İndirme limiti, byte 0'dan başlayan isteklerde atomik koşullu `$inc` ile tüketilir (12 eşzamanlı istekle test edildi). Aynı indirmenin sonraki Range parçaları limit dışıdır.
  - Dosya silinince linkleri iptal edilir. Public indirmeler ve başarısız kilit açma denemeleri audit log'a yazılır.
- **Kasa:** `drive_credentials` koleksiyonunda `keys.PurposeVault` ile, drive ID'ye bağlı olarak şifreli tutulur. Listelerde yalnız `hasCredentials` görünür; kurtarma export'una girmez. Görüntülemek owner parolası ister, rate-limit'lidir ve audit'lenir. Hesap kaldırılınca silinir. Pinakes bu bilgileri Drive erişimi için **asla** kullanmaz.
- **Audit log:** `audit` koleksiyonunda 180 gün TTL ile tutulur; owner Settings'te son 200 olayı görür.
- **Test ortamı:** `PINAKES_FAKE_DRIVE=1` yalnız E2E yığınları içindir. Bellek içi tek bir Drive oluşturur ve açılışta yüksek sesle uyarır.

## D-011 — İnceleme bulgularının düzeltmeleri (2026-11-10)

- **Paylaşım limiti ve Range.** Önceki tasarımda byte 0'dan başlamayan istekler sayılmıyordu; `bytes=1-` göndererek limit atlatılabiliyordu. Artık indirme hakkı tüketen her istek bir **indirme oturumu** başlatıyor (`HMAC(share key, dl|shareID|nonce|exp)`, 12 saat, yalnız o linkin content yoluna kapsamlı çerez).
  - Oturum dışındaki her istek bir hak tüketir.
  - Oturum içinde yalnız byte 0'dan başlamayan aralıklar (devam, video sarma) ücretsizdir.
  - Byte 0'dan başlayan her istek yeni indirme sayılır; bu yüzden oturum sınırsız tam indirmeye dönüştürülemez.
- **Kurtarma paketi.** Owner parolası yalnız yetkiyi kontrol ediyordu; paket düz JSON'du. Artık paket ayrı bir passphrase (≥12 karakter) ile `pinakes-envelope/v1` zarfına konuyor: Argon2id (64 MiB, t=3, p=4) ve AES-256-GCM, format dizesi AAD olarak bağlı. Açarken KDF parametreleri sınırlanır, böylece hazırlanmış bir dosya aşırı bellek tüketemez. Çözmek için `pinakes recovery-decrypt` kullanılır; M4 restore aynı zarfı okuyacak.
- **Gecikmeli Google kotası.** `SetDriveQuota` henüz yansımamış yazımları her okumada sıfırlıyordu ve bu, kapasitenin eksik sayılmasına yol açıyordu.
  - Artık `unaccountedBytes` yalnız Google'ın bildirdiği kullanım **arttığı kadar** düşer. Kullanım azalırsa (başka veriler silinmiş olabilir) Pinakes kendi yazımlarını saymaya devam eder.
  - 24 saati geçen bekleyen yazımlarda Google'ın rakamına güvenilir.
  - FULL kararı bekleyen yazımları da hesaba katar.
- **Güvenilir proxy.** `PINAKES_CLIENT_IP_HEADER` yalnız bağlantı `PINAKES_TRUSTED_PROXIES` listesinden geliyorsa dikkate alınır. Zincirli header'da sağdan ilk güvenilmeyen adres seçilir; bozuk değerde bağlantının kendi adresi kullanılır. Liste boşken header hiç kullanılmaz ve açılışta uyarı verilir.
- **Ertelenenler (M4):** MongoDB kimlik doğrulaması (keyFile + kullanıcı) ve paketten gerçek bir restore testi.

## D-012 — Restore (2026-11-11)

- `recovery` paketi export ve restore'u tek yerde toplar. Paket `store.ExportedCollections` içerir (settings, users, drives, entries, tombstones, garbage), artı master key ve parmak izi. Oturumlar, süren upload'lar, paylaşım linkleri, kasa ve audit pakete girmez.
- `pinakes restore` (stdin + `PINAKES_RECOVERY_PASSPHRASE`) yalnız **taze** bir kuruluma yükler: users, drives veya entries boş değilse reddeder. Taze kurulumun ilk açılışta yazdığı settings belgesi silinir. Kurulumun kendi anahtarı hiçbir veriyi şifrelemediği için silinmez, `master.key.unused-<zaman>` olarak kenara alınır ve paketin anahtarı yazılır. Kullanıcı ve hesap rezervasyonları sıfırlanır.
- Doğrulama:
  - Otomatik test: dosyalar yüklenir, biri silinir, export alınır, DB ve veri dizini kaybedilir, restore edilir ve yeni bir engine dosyaları birebir okur. Silinmiş dosya geri gelmez, ikinci restore reddedilir.
  - Pi'de container tatbikatı: export, `down -v`, taze yığın, `compose run app restore`, eski parolayla giriş 200.
- Prosedür `docs/BACKUP_AND_RECOVERY.md`'de.

## D-013 — MongoDB kimlik doğrulaması (2026-11-12)

- Mongo `--keyFile` ile auth açık çalışır. Tek üyeli replica set'te üyeler değişmediği için keyFile her açılışta container içinde rastgele üretilir ve hiçbir yere kaydedilmez.
- İki kullanıcı vardır:
  - Root `pinakes` (`MONGO_INITDB_ROOT_PASSWORD`): yalnız health check ve yönetim işleri için.
  - Uygulama `pinakes_app` (`PINAKES_MONGO_PASSWORD`): yalnız `pinakes` veritabanında `readWrite`. Pi'de doğrulandı: başka veritabanına yazamaz, admin kullanıcılarını okuyamaz, kullanıcı oluşturamaz.
- Uygulama kullanıcısını Mongo'nun health check'i, eksikse oluşturur. Böylece CasaOS Start/Restart dahil her yolda dış script gerekmez ve uygulama, kullanıcı hazır olana kadar başlamaz (`depends_on: service_healthy`). Parolayı değiştirmek için kullanıcı DB'de elle güncellenmelidir.
- Eski kurulumlarda tek parola vardı. `secrets.sh` root parolasını korur, uygulamaya yeni bir parola üretir. Pi'de geçiş yapıldı; master key ve root parolası değişmedi.
- Uygulama kimlik bilgilerini `PINAKES_MONGO_USERNAME` ve `PINAKES_MONGO_PASSWORD` değişkenlerinden okur ve URI'ye kaçışlı olarak ekler; parola URI'ye elle yazılmaz.
- **CasaOS:**
  - `deploy/casaos/secrets.sh` root'a özel `secrets.env` dosyasını birleştirir: OAuth anahtarlarını günceller, Mongo parolasını ilk seferde üretir (alfanümerik) ve `MONGO_INITDB_ROOT_PASSWORD`'ü ona eşitler.
  - Yeni kurulumlarda kullanıcıyı imajın `MONGO_INITDB_*` değişkenleri oluşturur.
  - Auth'tan önce kurulmuş sistemlerde `enable-mongo-auth.sh`, çalışan kimliksiz Mongo'ya auth açılmadan önce kullanıcıyı ekler.
  - Her iki script de idempotenttir. Mevcut Pi kurulumunda geçiş yapıldı; kimliksiz yazma artık reddediliyor.
- **Dev/CI:** `make up` rastgele parolayı `.env` dosyasına (gitignore'da) yazar. Test ve E2E yığınları sabit, tek kullanımlık bir parola kullanır. `test-remote-db` testleri ise ayrı, kimliksiz ve geçici bir Mongo kullanır.
- **Restore:** yeni kurulumun parolasıyla çalışır, çünkü paket DB kullanıcılarını değil veriyi taşır.

## D-014 — Parola uzunluğu ve sıfırlama (2026-11-14)

- Minimum parola uzunluğu 6 karakterdir (kullanıcı isteği); üst sınır 1024'tür. Argon2id ve rate limit değişmedi.
- **Kendi parolasını değiştirme:** mevcut parola gerekir. Diğer tüm oturumlar kapanır, isteği yapan tarayıcıya yeni bir oturum verilir.
- **Owner sıfırlaması:** 12 karakterlik, birbirine benzemeyen karakterlerden oluşan geçici bir parola üretilir ve yalnız bir kez gösterilir. Kullanıcının tüm oturumları kapanır. Audit kaydına parola yazılmaz.
- **Owner'ın kendi parolasını unutması:** `pinakes reset-password <kullanıcı>` komutu container içinde çalışır (`docker exec`). Sunucuya komut çalıştırabilen biri zaten veriyi kontrol ettiği için bu, bilinçli olarak yetkili bir kurtarma yoludur. E-posta ile sıfırlama yoktur, çünkü domain ve e-posta gerektirmeme ilkesi (D-008) geçerlidir.
- Belge: `docs/PASSWORD_RESET.md`.

## D-015 — İlk kayıt Owner olur, setup token kaldırıldı (2026-11-15)

D-006'daki setup token tamamen kaldırıldı: kod, yapılandırma, arayüz, belgeler ve testlerden. Yerine başka bir token da konmadı (kullanıcı kararı). Pinakes özel bir sunucudur; dağıtıma kimin ilk eriştiğini operatör kontrol eder.

- **Bootstrap:** yalnız `users` koleksiyonu tamamen boşken kayıt Owner oluşturur. Kullanıcıları olan ama Owner'ı olmayan bir DB (ör. elle düzenlenmiş ya da kısmi restore) kayıtla sahiplenilemez; Owner CLI ile geri alınır.
- **Atomiklik:** sayım ile insert arasındaki yarışı `single_owner` unique partial index çözer. Kaybeden istek sıradan kayıt gibi değerlendirilir ve kayıt varsayılan olarak kapalı olduğu için 403 alır. Tek insert crash-safe'tir. Açılışta Owner hiçbir zaman yeniden yaratılmaz.
- **Kurulum türleri:**
  - Taze: hiç hesap yok.
  - Mevcut ve restore edilmiş: hesap var.
  - Erişilemeyen DB: sayım hatası `503 db_unavailable` döner; arayüz kayıt formu yerine "tekrar dene" gösterir.
- **Kayıt alanları:** kullanıcı adı, e-posta ve parola. E-posta kısmi unique index'lidir (e-postası olmayan eski kullanıcılar çakışmaz). Girişte kullanıcı adı veya e-posta kabul edilir.
- **Owner kotası:** sınırsızdır (`quotaBytes = -1`; §13). Fiziksel kapasite ve diğer kullanıcıların rezervasyonları yine geçerlidir. Mevcut Owner'lar ilk açılışta idempotent bir migration ile sınırsıza geçer.
- **Migration mekanizması:** `store/migrate.go`, ileriye dönük ve idempotent adımları settings belgesindeki `migrations` listesiyle tek sefer çalıştırır.

## D-016 — Drive hesap kimliği, durum ayrımı ve yeniden yetkilendirme (2026-11-15)

- **Kimlik:** hesaplar Google'ın kalıcı `permissionId`'si (`googleId`) ile tanınır; e-posta yalnız etikettir. Unique kısmi index vardır. ID'si henüz kaydedilmemiş eski hesaplar ilk yeniden bağlamada e-postayla eşlenir ve ID'leri yazılır; aynı e-posta farklı bir ID ile gelirse ayrı hesap sayılır.
- **Durum ayrımı:** `auth` (OK / AUTH_REQUIRED) ile `storage` (ACTIVE / FULL / DRAINING / DISABLED) ayrı alanlardır. Gösterilen durum (HEALTHY, AUTH_REQUIRED, UNAVAILABLE, RATE_LIMITED, STORAGE_FULL, DRAINING, DISABLED) bunlardan ve `throttledUntil` / `unavailableUntil` zamanlarından `Describe` ile türetilir. Eski `status` alanı migration ile çevrilir; restore sonrası migration'lar yeniden çalışır.
- **Hata sınıfları:**
  - Yalnız `invalid_grant`, `invalid_client`, `unauthorized_client` ve token ucunun 400/401 yanıtları `ErrAuth` sayılır.
  - Token ucunun 5xx yanıtları, ağ hataları ve timeout'lar `ErrUnavailable`'dır.
  - Drive API 401 dönerse önce zorla token yenilenir; ancak yenileme de reddedilirse hesap AUTH_REQUIRED olur.
  - Sahibe yalnız hata sınıfı (`lastError`) gösterilir, sağlayıcının ham mesajı gösterilmez.
- **Bağlama akışı:** PKCE (S256), `access_type=offline`, `prompt=consent` kullanılır. Yeniden bağlamada `login_hint` verilir. State tek kullanımlıktır: hem tarayıcı çerezine hem de Mongo'daki 10 dakika TTL'li bir kayda (PKCE verifier, hedef hesap, owner) bağlıdır. Callback kimliği doğrular:
  - Bilinen hesapsa mevcut kayda yeniden bağlanır, kopya oluşmaz.
  - Hedefli yeniden bağlamada farklı bir hesap seçildiyse işlem reddedilir, yeni grant revoke edilir ve olay audit'e yazılır.
- **Test:** `drive.FakeConnector` yalnız `PINAKES_FAKE_DRIVE=1` ile açılır. Sahte bir onay sayfası (herhangi bir e-posta seçilebilir), hesap başına bellek içi Drive ve "yetkiyi geri alma" simülasyonu sağlar. Böylece bağlama, iptal, yanlış hesap ve yeniden bağlama hem Go testlerinde hem Playwright'ta uçtan uca sınanır. Gerçek Google entegrasyonu ayrıca, Faz C'de test edilecek.

## D-017 — Drive API dayanıklılığı, kotalar ve egress (2026-11-16)

- **Kaynak:** Google'ın Drive API usage limits sayfası (Kasım 2026'da kontrol edildi). 1 Mayıs 2026'dan sonra açılan projeler quota unit ile ölçülür: proje başına dakikada 1.000.000, kullanıcı başına dakikada 325.000; indirme 200, yazma/silme 50, listeleme 100, okuma 5 birim; proje başına günde 400 milyon birim ve 1 TB egress. Faturalama 2026 içinde, en az 90 gün önceden duyurularak başlayacak.
- **Guard katmanı** (`storage/guard.go`): engine'in her Drive çağrısı şunlardan geçer:
  - Hesap ve proje token bucket'ları, Google sınırlarının yarısıyla, birim maliyetine göre.
  - Hesap başına en fazla 4 eşzamanlı indirme.
  - Google'ın önerdiği kesik üstel geri çekilme (2ⁿ s + 0–1 s jitter, tavan 32 s), 45 saniyelik bir bütçe içinde. Yalnız idempotent çağrılar (indirme açılışı, silme, kota) ve yalnız geçici hatalar ile rate limit yeniden denenir. Akan upload gövdesi yeniden denenmez; istemci chunk'ı tekrar gönderir.
  - Ardışık 5 geçici hatada circuit breaker 60 saniye açılır (`unavailableUntil`, durum UNAVAILABLE) ve yeni yerleşim o hesabı atlar. İlk başarı devreyi kapatır.
  - Metrikler: çağrı, sınıfa göre hata, yeniden deneme, quota unit ve bayt sayıları, `/api/v1/admin/metrics`.
- GC ve kota yenileme `WithoutRetries` ile çalışır; zaten periyodiktirler, bir worker'ı yeniden deneme bütçesi boyunca tutmazlar.
- **Günlük egress:** sayaç Mongo'dadır (`usage`, TTL 8 gün), bu yüzden yeniden başlatmayla sıfırlanmaz. Varsayılan tavan 900 GiB/UTC günüdür; aşılırsa indirmeler `503 egress_limit` alır.
- **Zaman aşımları:** Google HTTP istemcisinde dial 15 s, TLS 15 s, yanıt başlığı 90 s. Gövde akışları çağıranın context'ine bağlıdır, böylece istemci bağlantıyı kestiğinde akış da iptal olur.
- **Politika:** hesap döndürme veya sınırları aşmaya yönelik trafik dağıtımı yapılmaz. Cloud projesine faturalama hesabı bağlanmaması önerilir.

## D-018 — Kimlik bilgisi kasası: isteğe bağlı, taze onay, yedekte mühürlü (2026-11-17)

- **Varsayılan kapalı.** Kasa `settings.credentialVault` ile açılır. Kasayı zaten kullanan kurulumlar bir migration ile açık kalır. Kapalıyken kaydetme ve gösterme `403 vault_disabled` döner; silme her zaman mümkündür.
- **Taze onay.** `POST /auth/confirm` parolayı yeniden doğrular ve yalnız o oturum için 5 dakikalık bir pencere açar. Kasada kaydetme, gösterme ve silme ile kurtarma dışa aktarımı bu pencereyi ister (`403 confirm_required`). Başarısız denemeler denetim kaydına `auth.confirm_failed` olarak yazılır ve rate limit uygulanır. Eski "her istekte parola gövdesi" yöntemi kaldırıldı.
- **Kullanım.** UI bilgiyi yalnız onaydan sonra gösterir ve kopyalama sağlar. "Google girişini aç" düğmesi accounts.google.com'u e-posta önceden seçili olarak açar. Parola Google'a hiçbir yolla otomatik gönderilmez; kullanıcı yapıştırır.
- **Yedek.** `drive_credentials` kurtarma paketine master key ile mühürlü hâliyle girer. Paketin kendisi passphrase ile ayrıca şifrelenir; geri yüklemede aynı master key geldiği için açılabilir.
- Kasa yalnız Drive hesaplarının Google giriş bilgileri içindir. Pi'nin yönetici parolası gibi sunucu sırları buraya konmaz.

## D-019 — Çökme kurtarma: rezervasyon sıfırlama, listeleme ile mutabakat, idempotent yükleme (2026-11-18)

- **Rezervasyonlar (kusur #1).** Sürücü rezervasyonu yalnız tek bir chunk PUT'u boyunca yaşar. Pinakes tek örnek çalıştığı için açılışta uçuşta hiçbir işlem olamaz; `reservedBytes` sıfırlanır ve sıfırlanan hesap sayısı loglanır. Kullanıcı kota rezervasyonları upload belgelerine bağlıdır, yeniden başlatmada geçerli kalır ve dokunulmaz. Kalıcı işlem kayıtları (op log) bilinçli olarak eklenmedi: aynı sorunu daha fazla yazma ve daha fazla durumla çözerdi.
- **Yetimler (kusur #2).** Çökme, Drive yüklemesi ile `AddChunk` arasında kalırsa nesne izsiz kalır. Bunun yerine Provider'a `List` eklendi. Mutabakat, klasördeki her nesneyi şu sınıflara ayırır:
  - kullanımda (dosya veya yarım upload),
  - silme kuyruğunda,
  - sahipsiz Pinakes parçası (`<24 hex>-<6 rakam>.pnk`),
  - yabancı dosya (hiçbir zaman silinmez).

  Ayrıca DB'de olup Drive'da olmayan parçaları "eksik" olarak raporlar. Referanslar listelemeden önce okunur; arada kaydedilen nesne genç kalır ve 24 saatlik grace süresiyle korunur. Silme yalnız Owner'ın taze parola onayıyla, GC kuyruğu üzerinden yapılır ve denetim kaydına yazılır. Eksik parça bulunursa panoya bildirim düşer.
- **Yükleme oluşturma (kusur #4).** `Idempotency-Key` aynı sahibin açık oturumunu döndürür; aynı anahtarla farklı ad, boyut veya klasör 409 alır. Web istemcisinin anahtarı klasör, ad, boyut ve mtime'dan türetilir, böylece sayfa yenilendikten sonra aynı dosya seçilince yükleme kaldığı yerden devam eder. Bağlantı hatasında oturum silinmez; süresi 24 saatte dolar. Aynı ad, upload başlarken reddedilir: üzerine yazılmaz, otomatik yeniden adlandırılmaz.
- **drive.file sonucu.** Bir OAuth istemcisi yalnız kendi projesinin oluşturduğu dosyaları görür. Proje değiştirmek eski parçaları "eksik" yapar. Faz C'de karar verilmeli (TASKS).

## D-020 — Kurtarma paketi v2 ve çökmeye dayanıklı geri yükleme (2026-11-19)

- **Snapshot.** Dışa aktarım `snapshot` read concern'lü tek bir oturumla okunur. Tamamlanan bir upload (entry + kota, tek transaction) pakete ya tamamen girer ya hiç girmez. Bu, Mongo'nun varsayılan 5 dakikalık snapshot geçmişiyle sınırlıdır; ev sunucusu ölçeğinde yeterli.
- **Paket v2.** Format kimliği aynı kaldı (`pinakes-recovery/v1`), `version: 2` eklendi. Paket şunları taşır:
  - koleksiyon başına SHA-256 (belgeler `_id` sırasıyla, satır sonlu) ve sayı,
  - uygulanmış migration listesi.

  v1 paketleri sağlama toplamı olmadan geri yüklenir.
- **Uyumluluk.** Pakette bu sürümün bilmediği bir migration varsa paket daha yeni bir sürümden gelmiştir; geri yükleme reddedilir. Daha eski paketler `ReapplyMigrations` ile güncellenir.
- **Çökmeye dayanıklılık.** Geri yükleme önce `restore_state` koleksiyonuna paketin hash'ini içeren bir işaretçi yazar. İşaretçi duruyorsa:
  - uygulama açılmaz (`ErrInterrupted`),
  - aynı paketle yeniden çalıştırma yalnız dışa aktarılan koleksiyonları temizleyip baştan yükler,
  - farklı bir paket reddedilir.

  Mongo transaction'ı bilinçli olarak kullanılmadı: büyük veride yaşam süresi sınırına takılır, işaretçi yöntemi takılmaz.
- **Kuru çalıştırma.** `restore --dry-run` paketi tamamen doğrular (format, anahtar, sağlama toplamları, belge ayrıştırma, uyumluluk, hedefin boş olması) ve hiçbir şey yazmaz.
- **`pinakes backup`.** Şifreli paketi stdout'a yazar. Passphrase ortam değişkeninden okunur, cron ile `docker exec --env-file` üzerinden çalıştırılır ve denetim kaydına yazılır.

## D-021 — Boşaltma ve yeniden dengeleme işleri (2026-11-20)

- **İş modeli.** `jobs` koleksiyonunda en fazla bir aktif iş bulunur (`active: true` üzerinde benzersiz kısmi indeks). İlerleme her parçadan sonra kaydedilir: kaynak başına imleç, taşınan sayısı/bayt ve başarısızlık listesi. Yeniden başlatmada iş aynı yerden devam eder.
- **Taşıma adımı.** Şifreli parça çözülmeden kopyalanır; AAD dosya ve indeksi bağlar, hesabı bağlamaz. Doğrulama Google'ın kopya için hesapladığı MD5 ile yapılır, bu yüzden yeniden indirmeye ve ek egress'e gerek kalmaz. Geçiş tek transaction'dır: manifest güncellenir, hedef sayaçları artırılır ve eski nesne GC kuyruğuna (`EncSize` ile) eklenir; kaynak sayaçları GC silince düşer. Dosya silinmiş ya da parça değişmişse kopya atılır. Çökmede kopya yetim kalır ve mutabakat onu bulur.
- **Bitiş kuralı (boşaltma).** İş, şu koşullar birlikte sağlanınca biter: bir geçişte hiçbir şey taşınmamış olmalı, geçiş başında kaynakta yarım upload bulunmamalı ve geçiş sonunda da bulunmamalı. Kaynak DRAINING olduğu için geçiş sırasında oraya yeni parça yazılamaz. Owner hesabı yeniden kullanıma alırsa iş kendini iptal eder.
- **Bekleme.** Yer yoksa, egress sınırı dolmuşsa, yetki gerekiyorsa, Google'a ulaşılamıyorsa veya yarım upload varsa iş başarısız olmaz, `waiting` alanıyla bekler. Kalıcı hatalar (örneğin Google'da olmayan parça) listelenir ve atlanır.
- **Dengeleme.** Plan başta hesaplanır: ortalama doluluğun 5 puan üstündeki her hesaptan, ortalamaya inecek kadar bayt taşınır. Bu bayt, hesabın kendi Pinakes baytlarıyla sınırlıdır. Kota raporu gecikmeli olduğu için plan iş boyunca sabit kalır; aksi hâlde aşırı taşıma olurdu. Hedef, mevcut yerleşim kuralıyla (en düşük öngörülen doluluk) seçilir.
