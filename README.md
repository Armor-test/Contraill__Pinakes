# Pinakes

Birden çok Google Drive hesabını tek, şifreli bir depolama havuzu olarak kullanan, kendi sunucunda çalışan çok kullanıcılı dosya deposu.

> Durum: erken geliştirme (M1). Gerçek veri için henüz kullanmayın.

## Çalıştırma

Gereken tek şey Docker ve Docker Compose. Testler de container içinde çalışır.

```sh
make up      # http://localhost:8080  (app + MongoDB replica set)
make test    # Go unit + Mongo integration, gofmt/vet, web lint/build, OpenAPI lint
make e2e     # Playwright, kendi projesi ve volume'leriyle geçici yığında (port 8081)
make down
```

### Geliştirme makinesi + uzak çalışma ortamı (ör. CasaOS kurulu Raspberry Pi)

Derleme ve testler hızlı makinede, uygulama ise uzak makinede çalışır. Uzak makinede yalnız Docker gerekir.

```sh
make test-remote-db REMOTE=<ssh-host>  # Go testleri yerelde; Mongo uzakta (SSH tüneli)
make deploy REMOTE=<ssh-host>          # arm64 derle, gönder, CasaOS uygulaması olarak kur (port 8080)
make e2e-remote REMOTE=<ssh-host>      # geçici yığın uzakta (8081), Playwright yerelde
```

`deploy` uygulamayı `/var/lib/casaos/apps/pinakes` altına bir CasaOS uygulaması olarak kurar; veriler `/DATA/AppData/pinakes` altında tutulur. Yerelde Playwright'ın kendi tarayıcısı yoksa sistemdeki `chromium` kullanılır (`PINAKES_E2E_CHROMIUM`).

Ne Docker ne Mongo olmadan hızlı geri bildirim için `make test-unit` kullanın (Mongo testleri atlanır).

## Yapılandırma

| Değişken | Varsayılan |
|---|---|
| `PINAKES_ADDR` | `:8080` |
| `PINAKES_MONGO_URI` | `mongodb://localhost:27017/?directConnection=true` |
| `PINAKES_MONGO_DB` | `pinakes` |
| `PINAKES_WEB_DIR` | boş (SPA servis edilmez) |
| `PINAKES_SETUP_TOKEN` | boş: ilk açılışta rastgele üretilir ve log'a yazılır |
| `PINAKES_COOKIE_SECURE` | `true` (TLS'siz LAN erişimi için `false`) |
| `PINAKES_CLIENT_IP_HEADER` | boş (örn. Cloudflare arkasında `CF-Connecting-IP`) |
| `PINAKES_DEFAULT_QUOTA_BYTES` | `5368709120` (5 GiB) |

İlk açılışta `docker compose logs app` çıktısındaki `setup_token` ile web arayüzünden Owner hesabını oluşturun.

Ayrıntılar için: [ARCHITECTURE.md](ARCHITECTURE.md), [DECISIONS.md](DECISIONS.md), [TASKS.md](TASKS.md), API: [backend/api/openapi.yaml](backend/api/openapi.yaml).
