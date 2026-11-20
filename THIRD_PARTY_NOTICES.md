# Third-party notices

Pinakes is built on the components below. All of their licences allow use in a self-hosted application, including modification and redistribution with the notices kept.

| Component | Used for | Licence |
|---|---|---|
| Go standard library, `golang.org/x/crypto`, `golang.org/x/oauth2`, `golang.org/x/time` | Server, Argon2id, HKDF, OAuth, rate limiting | BSD-3-Clause |
| `google.golang.org/api` and its Google Cloud dependencies | Google Drive API client | BSD-3-Clause / Apache-2.0 |
| `go.mongodb.org/mongo-driver/v2` | MongoDB client | Apache-2.0 |
| MongoDB Community Server 8.0 (container image, not linked) | Database | SSPL-1.0 (runs unmodified as a separate service; Pinakes does not offer MongoDB as a service) |
| React, React DOM | Web UI | MIT |
| `@noble/hashes` | SHA-256 in the browser (plain-HTTP LAN origins lack WebCrypto) | MIT |
| IBM Plex Sans and Mono (`@fontsource`) | Typeface | SIL Open Font License 1.1, texts shipped with the UI at `/licenses/` |
| Vite, TypeScript, ESLint, Playwright | Build and test tooling, not shipped | MIT / Apache-2.0 |
| Distroless `static-debian12` (container base) | Runtime image | Apache-2.0 and Debian package licences |

Full licence texts are in each module (`go list -m all`, `web/node_modules/*/LICENSE`).

Design ideas such as Drive quota probing and upload failover were informed by [SFree](https://github.com/siberianbearofficial/sfree) (MIT). No code was copied.
