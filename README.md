# Vaca
  Vaca is the primary repository for a microservices-based job aggregator platform specifically tailored for the Ukrainian tech market.
It represents a full-cycle engineering solution that automates the collection, processing, and searching of job listings from various local platforms.

**Core stack:**

![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-4169E1?style=for-the-badge&logo=postgresql&logoColor=white)
![Elasticsearch](https://img.shields.io/badge/Elasticsearch-005571?style=for-the-badge&logo=elasticsearch&logoColor=white)
![RabbitMQ](https://img.shields.io/badge/RabbitMQ-FF6600?style=for-the-badge&logo=rabbitmq&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-DC382D?style=for-the-badge&logo=redis&logoColor=white)

[![codecov](https://codecov.io/gh/ReilEgor/Vaca/branch/develop/graph/badge.svg?token=CODECOV_TOKEN)](https://codecov.io/gh/ReilEgor/Vaca)

---

## Architecture & Core Logic
* **Coordinator Service (Go):** Handles API requests, manages tasks via RabbitMQ, and tracks real-time status in Redis.
* **Scrapers (Go):** High-performance workers using the `Colly` library to extract job listings from various platforms.
* **Data Processor (Go):** Processes incoming data streams, normalizes information, and persists it to storage.
* **Search Engine:** Powered by Elasticsearch using `MatchQuery` with `Fuzziness: "AUTO"` to handle typos in location and job titles.

### High-level flow:
`Client` → `CoordinatorService` → `RabbitMQ` → `Scrapers` → `DataService` → `PostgreSQL + Elasticsearch` → `CoordinatorService` → `Search Results`

<p align="center">
  <img height="600" alt="picture" src="https://github.com/user-attachments/assets/41e05924-8406-47b2-8096-36c9ffedcda6" />
  <img height="600" alt="picture" src="https://github.com/user-attachments/assets/608c22d5-0845-4359-82a2-74127e759d13" />
</p>

## API Reference

### Endpoints

| Type | Endpoint         | Description                                                                                                |
|------|------------------|------------------------------------------------------------------------------------------------------------|
| `POST` | /tasks           | Initiates a new background scraping process.                                                               |
| `GET`  | /tasks/{task_id} | Provide a non-blocking, real-time status update for the background work.                                   |
| `GET`  | /sources         | Provides a list of supported platforms.                                                                    |
| `GET`  | /vacancies       | Provides a clean, stable, and fast interface for the end-user to interact with the collected intelligence. |

### Query Parameters (`GET /vacancies`)

| Parameter    |   Type  | Required | Description                  |
|--------------|:-------:|-------------|------------------------------|
| query        |  string |     not     | Search query (e.g. "Golang") |
| requirements |  string |     not     | Job requirements             |
| location     |  string |     not     | City or region to search     |
| limit        | integer |     not     | Number of results per page   |
| offset       | integer |     not     | Offset for pagination        |

---

## Data Format (JSON)

### JSON (Request/Response Body)
Request Body (POST /tasks):
```json
{
  "keywords": ["junior", "python"],
  "sources": ["dou.ua"]
}
```
Response Body(POST /tasks):
```json
{
    "task_id": "74385192-4be2-45df-8a5b-f573bb341120",
    "status": "created",
    "created_at": "2026-02-02T16:57:32Z"
}
```

Request Body (GET /vacancies):
| Parameter    |   Value  |
|--------------|:-------:|
| query        |  golang |
| requirements |  "" | 
| location     |  "Київ" | 
| limit        | 10 | 
| offset       | 0 | 

Response Body(POST /tasks):
```json
{
    "items": [
        {
            "id": "e41a7823-7ace-4752-8650-5cfe379b47e1",
            "title": "Junior Golang Developer",
            "company": "Cossack Labs",
            "location": "Київ, Львів, віддалено",
            "description": "This position is open only to..",
            "link": "https://jobs.dou.ua/companies/cossack-labs/vacancies/...",
            "about": "",
            "requirements": "• At least 1.5 years..."
        }
    ],
    "total": 1
}
```

Response Body(GET /sources):
```json
{
    "sources": [
        {
            "id": "99c32bcf-2c64-4ddc-a72d-13ed6cd45dd9",
            "name": "dou.ua"
        }
    ],
    "total": 1
}
```

---

## Environment Variables (.env)
|     **Parameter**     |                          **Example Value**                          |
|:---------------------:|:-------------------------------------------------------------------:|
| POSTGRES_USER         | postgres                                                            |
| POSTGRES_PASSWORD     | secure_db_pass_2026                                                 |
| POSTGRES_DB           | service_db                                                          |
| DATA_PROCESSOR_DB_URL | postgres://example:example@postgres:5432/example_db?sslmode=disable |
| RABBITMQ_USER         | guest                                                               |
| RABBITMQ_PASS         | guest                                                               |
| RABBIT_URL            | amqp://guest:guest@rabbitmq:5672/                                   |
| ELASTICSEARCH_HOST    | elasticsearch                                                       |
| ELASTICSEARCH_PORT    | 9200                                                                |
| ELASTICSEARCH_URL     | http://elasticsearch:9200                                           |
| REDIS_HOST            | redis                                                               |
| REDIS_PORT            | 6379                                                                |
| REDIS_PASSWORD        | secure_db_pass_2026                                                 |
| HTTP_PORT             | 8080                                                                |

---

## Quick Start

### Prerequisites

- Docker + Docker Compose
- Git
- Go 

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

### HTTPS

```bash
sh ../scripts/https-cert.sh                 # self-signed, or trusted when mkcert is installed
(cd ../../Vaca-frontend && npm ci && npm run build -- --mode https)
docker compose -f docker-compose.yml -f docker-compose.vaca.yml -f docker-compose.https.yml up -d --build
```
The site is then https://localhost and Keycloak https://localhost:8443; plain HTTP is redirected. TLS ends at
the edge nginx. A realm imported before keeps its redirect addresses: add `https://localhost/*` to the client
`vaca_frontend` in the Keycloak console.

---

## License

Distributed under the MIT License. See `LICENSE` for more information.

**Developed by [YehorReil](https://github.com/ReilEgor)**



---

## UserService

Accounts, roles and personal data (ТЗ 4.1.2, 4.1.4, 4.1.5). Authentication is done by Keycloak (realm `vaca_realm`);
the service only verifies the JWT signature against the realm JWKS and takes the role (`user` / `manager` / `admin`)
from `realm_access.roles`. The profile is created on the first authenticated request. Blocked accounts get `403`.

Routed by nginx under `/api/v1/users/**` and `/api/v1/admin/**`. All routes need `Authorization: Bearer <token>`.

| Method | Path | Role | Description |
|--------|------|------|-------------|
| GET/PATCH/DELETE | `/users/me` | user | Profile (stack, experience, location, expected salary); delete own account |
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
| POST | `/internal/telegram/link` | `X-Internal-Token` | Called by the bot; not exposed through nginx |

Not done yet: creating manager accounts (needs the Keycloak admin API).

Checks: `make lint`, `make unit`, `make integration` (Docker needed).

## NotificationService

Consumes scraped vacancies from RabbitMQ, matches them against the filter-triggers of users with a linked Telegram
chat and delivers them (ТЗ 4.1.5).

* **Guaranteed delivery:** a message is acknowledged only after the notifications are stored in the outbox;
  unreadable messages go to `<queue>.dlq`. Delivery is at-least-once.
* **No duplicates:** one notification per user and vacancy link.
* **Retries:** exponential backoff, `failed` after 5 attempts or on a permanent Telegram error.
* **Preferences:** type opt-out, instant / hourly / daily, mute; at most 10 messages per user per hour,
  vacancies are merged into a digest.

| Method | Path | Role |
|--------|------|------|
| GET | `/api/v1/notifications` | user: own history |
| GET | `/api/v1/notifications/admin/log`, `/stats` | manager |
| POST | `/api/v1/notifications/admin/{id}/resend`, `/broadcast` | manager |
| GET/PUT | `/api/v1/notifications/admin/templates/{vacancy_digest\|message}` | manager |
| POST | `/internal/notify` | other services (`X-Internal-Token`) |
| POST | `/telegram/webhook` | Telegram (`X-Telegram-Bot-Api-Secret-Token`) |

Run the whole stack from `deployments/`:
`docker compose -f docker-compose.yml -f docker-compose.vaca.yml up --build`
(see Quick Start for the `.env`).

## PaymentService

Tariff plans, subscriptions and payments (ТЗ 4.1.6). **The gateway is a sandbox: no money moves**
(a token containing `decline` is refused). Only gateway tokens, brand and last 4 digits are stored.

| Method | Path (`/api/v1/billing`) | Role |
|--------|------|------|
| GET | `/plans` | public |
| GET/POST/DELETE | `/subscription` (POST `{"plan":"pro","trial":true}`, DELETE cancels auto-renewal) | user |
| GET/POST/DELETE | `/payment-methods`, PATCH `/payment-methods/{id}` (`label`, `exp_month`, `exp_year`), PUT `/payment-methods/{id}/default` | user |
| GET | `/transactions`, `/transactions/{id}/receipt` | user |
| GET/POST | `/manage/users/{id}/subscription`, `/transactions`, `/grant`, `/manage/transactions/{id}/refund` | manager |
| GET/PUT/DELETE | `/admin/plans`, `/admin/stats` | admin |

A refund takes an optional `{"amount_cents": n}`; without it everything left of the charge is returned. The access
ends once the whole charge is returned.

Charges are idempotent, the subscription changes in the same database transaction as the charge, and the tier is
pushed to the UserService with retries. A job reminds 3 days before a charge and retries a declined card for 3 days.

## Vacancy catalog and market analytics (DataProcessorService)

Scraped vacancies are normalized (markup, salary in monthly USD, city, level, work format, skills), deduplicated by
link and by title+company+location, versioned on change and archived after 30 days unseen (ТЗ 4.1.4).

| Method | Path | Role |
|--------|------|------|
| GET | `/api/v1/catalog/vacancies` (`query`, `location`, `source`, `experience`, `work_format`, `skill`, `limit`, `offset`), `/{id}` | user |
| POST/PATCH/DELETE | `/api/v1/catalog/vacancies[/{id}]`, GET `/{id}/history`, `/api/v1/catalog/stats` | manager |
| POST | `/api/v1/catalog/archive` | admin |
| GET | `/api/v1/catalog/runs` (`source`, `from`, `to`): scraper journal | manager |
| GET | `/api/v1/analytics/{salary-trend,demand,hubs,formats}` (`skill`, `experience`, `location`, `months` or `from`/`to`) | public |
| GET | `/api/v1/analytics/report` | manager |

## Keycloak and the smoke test

The realm `vaca_realm` (roles, client `vaca_frontend` with PKCE, password policy, lockout after 5 failed logins,
30-minute idle session, 15-minute password reset link) is imported from `deployments/keycloak/` by
`docker-compose.vaca.yml`. Assign `manager` / `admin` roles in the Keycloak console.

`sh scripts/smoke.sh` (or `make smoke`) builds a separate stack on ports 18880-18882, creates test users and walks
through the user, notification, catalog and billing flows. Telegram is not called: without a token it only logs.

**Scraper reliability (ТЗ 4.1.3.4):** every request to the source is logged, network errors, 429 and 5xx are retried
twice with backoff, pages without a title are recorded as parse errors, and a source with more than 70% errors within
5 minutes is paused for 5 minutes. Each run is stored in the journal.
