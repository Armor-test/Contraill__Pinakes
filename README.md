# Pinakes

Birden çok Google Drive hesabını tek, şifreli bir depolama havuzu olarak kullanan, kendi sunucunda çalışan çok kullanıcılı dosya deposu.

> Durum: erken geliştirme (M1). Gerçek veri için henüz kullanmayın.

## Çalıştırma

Gereken: Docker ve Docker Compose.

```sh
make up      # http://localhost:8080  (app + MongoDB replica set)
make test    # Go unit + Mongo integration testleri, web lint/build
make e2e     # Playwright smoke testleri
make down
```

Docker olmadan hızlı geri bildirim için `make test-unit` kullanın (Mongo testleri bu durumda atlanır).

Geliştirme ortamında backend'i `cd backend && go run ./cmd/pinakes`, frontend'i `cd web && npm run dev` ile çalıştırın. Vite `/api` isteklerini `:8080`'e yönlendirir.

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
