# Vaca
Vaca is the backend of a microservices-based job aggregator for the Ukrainian tech market. It collects IT vacancies
from DOU and Djinni, normalizes and deduplicates them, searches them (Elasticsearch with a PostgreSQL fallback),
shows market analytics, notifies users in Telegram and sells a Pro plan through LiqPay.

**Core stack:**

![Go](https://img.shields.io/badge/Go-1.25-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)
![Elasticsearch](https://img.shields.io/badge/Elasticsearch-005571?style=for-the-badge&logo=elasticsearch&logoColor=white)
![RabbitMQ](https://img.shields.io/badge/RabbitMQ-FF6600?style=for-the-badge&logo=rabbitmq&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-DC382D?style=for-the-badge&logo=redis&logoColor=white)
![Keycloak](https://img.shields.io/badge/Keycloak-4D4D4D?style=for-the-badge&logo=keycloak&logoColor=white)

[![codecov](https://codecov.io/gh/ReilEgor/Vaca/branch/develop/graph/badge.svg?token=CODECOV_TOKEN)](https://codecov.io/gh/ReilEgor/Vaca)

---

## Architecture & Core Logic

The Go services live in one workspace (`go.work`); `authkit`, `dbkit`, `scraperkit` and `pkg` are shared modules.

| Component | Role |
|-----------|------|
| **nginx** (gateway) | One entry point `/api/v1/**`: routes `users` and `admin` to UserService, `notifications` to NotificationService, `billing` to PaymentService, `catalog` and `analytics` to DataProcessorService, the rest to CoordinatorService. The edge nginx (`docker-compose.https.yml`) ends TLS. |
| **Keycloak** | Registration, login, password reset, roles (`user`, `manager`, `admin`). Services only verify the JWT. |
| **UserService** | Profiles, filter-triggers, saved vacancies, view history, Telegram binding, staff actions. |
| **DouScraper, DjinniScraper** | Workers on the shared `scraperkit` (net/http + goquery). They run on a schedule and on command, and publish the result to RabbitMQ. |
| **CoordinatorService** | Starts scraping tasks and reports their status; keeps the legacy raw-vacancy search. |
| **DataProcessorService** | Consumes scraped vacancies, normalizes and deduplicates them, keeps the catalog, analytics and the scraper journal in PostgreSQL. |
| **SearchService** (gRPC) | Elasticsearch: indexes the raw vacancies and the catalog index `catalog_v1`, answers catalog searches. |
| **StateService** (gRPC) | Task states in Redis. |
| **NotificationService** | Matches new vacancies with the filter-triggers, delivers Telegram messages, checks that the services are alive. |
| **PaymentService** | Plans, subscriptions, cards and transactions through LiqPay (or a sandbox). |

gRPC is used only for SearchService and StateService. All other calls are REST; `/internal/*` routes are protected by
`X-Internal-Token` and are not exposed through nginx.

### High-level flow
`DouScraper / DjinniScraper` → `RabbitMQ` → `DataProcessorService` → `PostgreSQL (catalog)` → every minute the changed
vacancies go through gRPC to `SearchService` → `Elasticsearch (catalog_v1)`.
`Client` → `nginx` → `DataProcessorService` → ids from Elasticsearch → filters, moderation, pagination and match
percent in `PostgreSQL`. If Elasticsearch does not answer within 2 s, the catalog falls back to PostgreSQL full-text
search, so the site keeps working.

---

## Environment Variables (.env)
Copy `deployments/.env.example` to `deployments/.env`. Every variable is described there. Required to start:

| **Variable** | **Purpose** |
|:--|:--|
| POSTGRES_USER, POSTGRES_PASSWORD, POSTGRES_DB | Main PostgreSQL database |
| DATA_PROCESSOR_DB_URL, USER_DB_URL | Connection strings of the catalog and of the user, payment and notification services |
| KC_BOOTSTRAP_ADMIN_USERNAME, KC_BOOTSTRAP_ADMIN_PASSWORD | First administrator of the Keycloak console |
| KEYCLOAK_JWKS_URL, KEYCLOAK_ISSUER | Where the services read the realm keys and which `iss` they accept |
| KEYCLOAK_ADMIN_CLIENT_SECRET | Secret of the client that lets UserService create and delete accounts |
| INTERNAL_TOKEN | Shared secret of service-to-service calls |
| SETTINGS_KEY | Passphrase that encrypts the bot token and the gateway key saved in the admin panel (AES-256-GCM) |
| RABBITMQ_USER, RABBITMQ_PASS, RABBIT_URL | RabbitMQ |
| REDIS_PASSWORD | Redis |
| TELEGRAM_BOT_TOKEN, TELEGRAM_WEBHOOK_SECRET, TELEGRAM_POLLING | Optional: without a token messages are only logged; polling is for a machine without a public address |
| SCRAPE_INTERVAL, SCRAPE_QUERIES, SCRAPE_MAX_VACANCIES, SCRAPE_PAGE_DELAY | Scraper schedule (0 turns it off), searches, limit of one run, pause between requests |
| SITE_URL, PUBLIC_API_URL | LiqPay: where the customer returns and an address LiqPay can reach for callbacks |

---

## Quick Start

### Prerequisites

- Docker + Docker Compose
- Git
- Go 1.25 (only to run the tests and linters)
- Node.js (only to build the web client for HTTPS)

### Run with Docker Compose (recommended)

```bash
# 1. Clone
git clone https://github.com/ReilEgor/Vaca-backend
cd Vaca-backend/deployments

# 2. Create .env and replace every "change_me" / "change-me" and password
cp .env.example .env

# 3. Run: the application, then backups and monitoring
docker compose -f docker-compose.yml -f docker-compose.vaca.yml -f docker-compose.ops.yml up -d --build
```
Wait a few minutes on the first start. The API is on http://localhost/api/v1, Keycloak on http://localhost:8081,
Grafana on http://localhost:3000. The web client is a separate repository,
[Vaca-frontend](https://github.com/ReilEgor/Vaca-frontend).

The first administrator is created in the Keycloak console: realm `vaca_realm`, a user with the realm role `admin`.
Managers are then created by the administrator in the web client (Management → Users → New manager).

### HTTPS

```bash
sh ../scripts/https-cert.sh                 # self-signed, or trusted when mkcert is installed
(cd ../../Vaca-frontend && npm ci && npm run build -- --mode https)
docker compose -f docker-compose.yml -f docker-compose.vaca.yml -f docker-compose.https.yml up -d --build
```
The site is then https://localhost and Keycloak https://localhost:8443; plain HTTP is redirected. TLS ends at
the edge nginx. A realm imported before keeps its redirect addresses: add `https://localhost/*` to the client
`vaca_frontend` in the Keycloak console. A self-signed certificate makes the browser warn: open both addresses once
and accept them, otherwise the login does not work.

### Tests

```bash
make unit          # unit tests with the race detector
make integration   # repository tests on a real PostgreSQL (Docker needed)
make lint          # golangci-lint
make smoke         # the whole stack with Keycloak (Docker needed)
```
`make integration` runs the tests with the `integration` tag on a real PostgreSQL started by Testcontainers; without
the tag those tests are skipped.

Backups and monitoring: [deployments/OPERATIONS.md](deployments/OPERATIONS.md).

---

## License

Distributed under the MIT License. See `LICENSE` for more information.

**Developed by [YehorReil](https://github.com/ReilEgor)**

---

## CoordinatorService

Starts scraping tasks and reports their progress (task states are kept by StateService in Redis). The catalog, the
users and the money are not here. It also answers the legacy search over the raw Elasticsearch index `vacancies`;
the web client uses the catalog below.

| Method | Path (`/api/v1`) | Description |
|--------|------|-------------|
| POST | `/tasks` | Start a scraping task (`{"keywords": ["golang"], "sources": ["dou.ua"]}`) |
| GET | `/tasks/{id}` | Progress of a task |
| GET | `/sources` | Supported sources |
| GET | `/vacancies` | Legacy search of the raw index (`query`, `requirements`, `location`, `limit`, `offset`) |

A manager starts scraping from the web client (Management → Scraper), which calls `POST /catalog/runs` of the
catalog.

## UserService

Accounts, roles and personal data (ТЗ 4.1.2, 4.1.4, 4.1.5). Authentication is done by Keycloak (realm `vaca_realm`);
the service only verifies the JWT signature against the realm JWKS and takes the role (`user` / `manager` / `admin`)
from `realm_access.roles`. The profile is created on the first authenticated request. Blocked accounts get `403`.

Routed by nginx under `/api/v1/users/**` and `/api/v1/admin/**`. All routes need `Authorization: Bearer <token>`.

| Method | Path | Role | Description |
|--------|------|------|-------------|
| GET/PATCH/DELETE | `/users/me` | user | Profile (stack, experience, location, work format, expected salary); delete own account |
| GET/PUT | `/users/me/notification-settings` | user | Frequency, types, mute |
| GET/POST | `/users/me/subscriptions` | user | Filter-triggers; limit 3 (default plan) / 20 (pro) active |
| PATCH/DELETE | `/users/me/subscriptions/{id}` | user | Edit, pause, remove |
| GET | `/users/me/saved` | user | Saved vacancies (`limit`, `offset`) |
| PUT/DELETE | `/users/me/saved/{vacancy_id}` | user | Save (snapshot in body) / remove |
| GET/POST | `/users/me/history` | user | View history |
| POST | `/users/me/telegram/code` | user | One-time code (10 min) to bind a Telegram chat |
| DELETE | `/users/me/telegram` | user | Unlink Telegram |
| GET | `/admin/users`, `/admin/users/{id}`, `/admin/users/{id}/activity` | manager | Users and audit trail (manager sees only users, admin also managers) |
| PUT | `/admin/users/{id}/plan` | manager | Change tariff plan |
| POST | `/admin/users/{id}/block` | manager | Block |
| POST | `/admin/users/{id}/unblock`, DELETE `/admin/users/{id}` | admin | Unblock, delete |
| POST | `/admin/managers` | admin | Create a manager account in Keycloak |
| POST | `/internal/telegram/link` | `X-Internal-Token` | Called by the bot; not exposed through nginx |

Actions of the staff are written to the activity journal. Checks: `make lint`, `make unit`, `make integration`
(Docker needed).

## NotificationService

Consumes scraped vacancies from RabbitMQ, matches them against the filter-triggers of users with a linked Telegram
chat and delivers them (ТЗ 4.1.5). It also checks the other services every 30 s and tells the administrators with
a linked Telegram when one goes down and when it comes back.

* **Guaranteed delivery:** a message is acknowledged only after the notifications are stored in the outbox;
  unreadable messages go to `<queue>.dlq`. Delivery is at-least-once.
* **No duplicates:** one notification per user and vacancy link.
* **Retries:** exponential backoff, `failed` after 5 attempts or on a permanent Telegram error (both limits can
  be changed in the admin panel).
* **Preferences:** type opt-out, instant / hourly / daily, mute; at most 10 messages per user per hour by default,
  vacancies are merged into a digest.
* **Channel settings:** the bot token is entered in the admin panel and stored encrypted.

| Method | Path | Role |
|--------|------|------|
| GET | `/api/v1/notifications` | user: own history |
| GET | `/api/v1/notifications/admin/log`, `/stats` | manager |
| POST | `/api/v1/notifications/admin/{id}/resend`, `/broadcast` | manager |
| GET/PUT | `/api/v1/notifications/admin/templates/{vacancy_digest\|message}` | manager |
| POST | `/internal/notify` | other services (`X-Internal-Token`) |
| POST | `/telegram/webhook` | Telegram (`X-Telegram-Bot-Api-Secret-Token`) |

## PaymentService

Tariff plans, subscriptions and payments (ТЗ 4.1.6). The gateway is chosen in the admin panel: **LiqPay** (the card is
entered on the LiqPay page, the callback is checked by its signature) or a **sandbox** where no money moves (a token
containing `decline` is refused). Only gateway tokens, brand and last 4 digits are stored; the private key of the
gateway is encrypted.

| Method | Path (`/api/v1/billing`) | Role |
|--------|------|------|
| GET | `/plans`, `/provider` | public / user |
| GET/POST/DELETE | `/subscription` (POST `{"plan":"pro","trial":true}`, DELETE cancels auto-renewal) | user |
| POST | `/checkout`, `/checkout/{order}/confirm` | user: LiqPay page for a card or a plan |
| POST | `/liqpay/callback` | LiqPay (signed) |
| GET/POST/DELETE | `/payment-methods`, PATCH `/payment-methods/{id}` (`label`, `exp_month`, `exp_year`), PUT `/payment-methods/{id}/default` | user |
| GET | `/transactions`, `/transactions/{id}/receipt` | user |
| GET/POST | `/manage/users/{id}/subscription`, `/transactions`, `/grant`, `/manage/transactions/{id}/refund` | manager |
| GET/PUT/DELETE | `/admin/plans`, `/admin/stats`, `/admin/gateway` | admin |

A refund takes an optional `{"amount_cents": n}`; without it everything left of the charge is returned. The access
ends once the whole charge is returned.

Charges are idempotent, the subscription changes in the same database transaction as the charge, and the tier is
pushed to the UserService with retries. A job reminds 3 days before a charge and retries a declined card for 3 days.

## Vacancy catalog and market analytics (DataProcessorService)

Scraped vacancies are normalized (markup, salary in monthly USD, city, level, work format, skills), deduplicated by
link and by title+company+location, versioned on change and archived after 30 days unseen (ТЗ 4.1.4).

**Search.** The text query goes to Elasticsearch through SearchService (index `catalog_v1`: synonyms such as
`k8s` = `kubernetes` and `golang` = `go`, tolerance to typos, weights title and skills 3, company 2). Elasticsearch
returns only the ids; filters, moderation status, pagination, sorting and the match percent are applied in
PostgreSQL. The changed vacancies are copied to the index every minute (everything at the start). When the index does
not answer within 2 s, the same query runs on the PostgreSQL full-text index.

**Match percent.** `my_city`, `my_format` and the skills of the profile give every vacancy a percent: technologies
60%, experience 15%, salary 15% and place (city and work format) 10%. `sort=match` orders by it.

| Method | Path | Role |
|--------|------|------|
| GET | `/api/v1/catalog/vacancies` (`query`, `location`, `source`, `experience`, `work_format`, `skill`, `sort`, `limit`, `offset`), `/{id}` | user |
| GET | `/api/v1/catalog/sources` | user |
| POST/PATCH/DELETE | `/api/v1/catalog/vacancies[/{id}]`, GET `/{id}/history`, `/api/v1/catalog/stats` | manager |
| POST | `/api/v1/catalog/runs`: start scraping | manager |
| POST | `/api/v1/catalog/archive` | admin |
| GET | `/api/v1/catalog/runs` (`source`, `from`, `to`): scraper journal | manager |
| GET | `/api/v1/analytics/{salary-trend,demand,hubs,formats}` (`skill`, `experience`, `location`, `months` or `from`/`to`) | public |
| GET | `/api/v1/analytics/report` | manager |

The analytics are read from a materialized view that the rules of the administrator (minimum sample, salary range,
excluded sources, refresh interval) control.

## Keycloak and the smoke test

The realm `vaca_realm` (roles, client `vaca_frontend` with PKCE, password policy, lockout after 5 failed logins,
30-minute idle session, 15-minute password reset link) is imported from `deployments/keycloak/` by
`docker-compose.vaca.yml`. Assign `manager` / `admin` roles in the Keycloak console.

`sh scripts/smoke.sh` (or `make smoke`) builds a separate stack on ports 18880-18882, creates test users and walks
through the user, notification, catalog and billing flows. Telegram is not called: without a token it only logs.

**Scraper reliability (ТЗ 4.1.3.4):** every request to the source is logged, network errors, 429 and 5xx are retried
twice with backoff, pages without a title are recorded as parse errors, and a source with more than 70% errors within
5 minutes is paused for 5 minutes. Each run is stored in the journal.
