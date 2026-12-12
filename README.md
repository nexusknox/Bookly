# Bookly

Bookly is an appointment booking and management platform for service businesses such as
barbershops, salons, dental clinics, tutors and consultants. Customers find businesses and book
appointments; business owners manage their services, schedules and bookings; administrators
manage the platform.

It is a server-rendered Go web application backed by PostgreSQL.

## Status

| Phase | Scope | Status |
|-------|-------|--------|
| 1 | Project foundation and authentication | **Complete** |
| 2 | Business and service management | **Complete** |
| 3 | Scheduling and availability engine | **Complete** |
| 4 | Appointment booking | Not started |
| 5 | Notifications | Not started |
| 6 | Reviews and ratings | Not started |
| 7 | Dashboards and analytics | Not started |
| 8 | Search, filtering and UX | Not started |
| 9 | Administration and security hardening | Not started |
| 10 | Testing and deployment | Not started |

See [TODO.md](TODO.md) for planned work and known gaps.

## Tech stack

- **Go 1.25+**: the standard library (`net/http`, `database/sql`, `html/template`, `log/slog`)
- **PostgreSQL 14+** through the `pgx` driver
- **bcrypt** (`golang.org/x/crypto`) for password hashing
- **Bootstrap 5** and vanilla JavaScript on the frontend; no frontend framework

Those two modules (`pgx` and `x/crypto`) are the only third-party dependencies.

## Project layout

```
cmd/bookly/            entry point: serve, migrate, create-admin
internal/
  config/              environment configuration (+ optional .env loader)
  logging/             slog logger setup
  database/            connection pool and migration runner
  models/              domain types and shared errors
  repository/          all SQL (parameterized queries only)
  auth/                password hashing and session tokens
  validation/          input validation helpers
  availability/        pure slot calculation engine (no HTTP or SQL)
  service/             business logic (auth, dashboards, businesses, services, directory,
                       schedules, availability and reservations)
  middleware/          logging, recovery, security headers, authn/authz
  handlers/            thin HTTP handlers and routes
  render/              html/template rendering
  storage/             uploaded image storage (local disk)
  jobs/                background task scheduler
  testutil/            in-memory stores and test DB helper (tests only)
migrations/            versioned SQL migrations (embedded in the binary)
web/
  templates/           layouts/, partials/, pages/
  static/              css/, js/
```

## Architecture

The request path is **handler → service → repository → PostgreSQL**.

- **Handlers** parse forms, call one service method and render a template or redirect. They hold
  no business rules.
- **Services** hold the business rules: validation, password checks, session lifecycle and role
  rules. Each service depends on small interfaces such as `UserStore` and `SessionStore` that it
  defines itself. This lets unit tests use in-memory fakes and a controllable clock.
- **Repositories** are the only code that talks SQL. They take a `DBTX` interface, so the same
  code works with `*sql.DB` or inside a `*sql.Tx`.
- **Dependency injection is explicit.** `cmd/bookly/main.go` builds everything and passes it
  down. There is no global mutable state.
- **Templates and static files are embedded** with `embed`, so deployment is a single binary.
  Each page is parsed together with the base layout and partials, so page blocks never collide.
  Output is buffered so that a template error returns a clean 500 instead of half a page.

### Authentication and sessions

- **Passwords:** hashed with bcrypt at cost 12. Passwords longer than bcrypt's 72-byte limit are
  rejected rather than silently truncated. A login for an unknown email still runs a dummy
  bcrypt comparison, so response timing doesn't reveal which emails are registered.
- **Session tokens:** 32 random bytes, sent to the browser in a cookie that is `HttpOnly`,
  `SameSite=Lax`, `Secure` in production, with `Path=/`. Only the **SHA-256 hash** of the token
  is stored, so a database leak does not expose usable sessions.
- **Expiry:** sessions have an absolute lifetime (`SESSION_DURATION`). Expired sessions are
  rejected and deleted when used, and a background job purges them every
  `SESSION_CLEANUP_INTERVAL`.
- **Session rotation:** logging in discards any session the browser already had. Logging out
  deletes the session row and clears the cookie.
- **Suspended accounts** cannot log in. Their existing sessions are rejected and deleted on the
  next request. The "suspended" message only appears after a correct password, so it can't be
  used to probe which emails exist.
- **Authorization** is enforced per route on the server:
  - `RequireAuth` redirects anonymous users to `/login?next=…`.
  - `RequireRole` returns 403 for users without the required role.
  - `?next=` only accepts local paths, which prevents open redirects.
- **Roles:** customer and business owner are self-registered. Administrators can only be created
  with the `create-admin` CLI command.

### Business and service management (Phase 2)

- **Ownership:** owner routes live under `/dashboard/businesses` and are limited to the
  `business_owner` role. Every service method also takes the signed-in owner's ID and loads the
  business first. A business owned by someone else is reported as *not found* (HTTP 404), so its
  existence is not revealed. Repository writes repeat the check in SQL
  (`WHERE id = $1 AND owner_id = $2`), and service and image queries are always scoped by
  business ID. A service ID from one business can never reach another business's service.
- **Status:** owners can activate or deactivate a business. Only active businesses and active
  services appear in the public directory. Administrators suspend businesses (Phase 9). An owner
  cannot reactivate a suspended business, and the SQL refuses to do so too.
- **Slugs:** generated from the name when the business is created (`fresh-cuts`, then
  `fresh-cuts-2`, …). They stay the same when the business is renamed, so links keep working.
- **Services:** prices are stored in minor units (`price_cents`) in the business's currency.
  Durations, preparation time (`buffer_before_minutes`) and clean-up time
  (`buffer_after_minutes`) are whole minutes. Names are unique per business, case-insensitively.
  Services can be deactivated (hidden from customers) or deleted. A service that has
  appointments cannot be deleted; the owner is asked to deactivate it instead.
- **Uploads:** logos and gallery images (up to 12 per business) go to `BUSINESS_IMAGE_DIR`.
  Each upload is limited to `MAX_UPLOAD_SIZE` bytes. The type is detected from the file
  contents, never from the client's name or header, and only JPEG, PNG and WebP up to
  8000×8000 px are accepted. Files are stored under random names (`<32 hex>.png`). They are
  served from `/uploads/{name}` with a fixed `Content-Type`, `nosniff` and a sandboxing CSP.
  Only names in that format are served.
- **Directory:** case-insensitive name search (LIKE wildcards in the query are escaped),
  category filter and pages of 12, ordered by name.

### Scheduling and availability (Phase 3)

Owners configure each business at `/dashboard/businesses/{id}/schedule`:

- **Weekly working hours:** one opening window per weekday. Days without one are closed.
  Closing at `00:00` means open until midnight.
- **Breaks:** recurring periods on a weekday, such as lunch. They must fall inside that day's
  hours, and they are removed from the bookable time.
- **Closed dates:** inclusive date ranges such as holidays or vacations. Ranges may overlap.
- **Special hours:** one or more opening windows for a specific date. They replace that
  weekday's regular hours and breaks, and can open a day that is normally closed.
- **Booking rules:** minimum notice (minutes), booking window (days ahead) and slot interval
  (the spacing of offered start times). Defaults: 60 minutes, 60 days and 15 minutes.

Precedence for a date: a closure, then special hours, then the weekly hours minus breaks.

**Time zones.** Hours are wall-clock times in the business's IANA time zone
(`businesses.timezone`). They are stored as minutes after local midnight, while appointments are
stored as `TIMESTAMPTZ` instants. "Today", the booking window and closures are evaluated in the
business's time zone, not the server's. For each date the engine converts wall-clock times to
instants:

- On a spring-forward day the skipped hour is never offered, and a window that spans it is
  really one hour shorter.
- On a fall-back day the repeated hour is offered once, at its first occurrence, and windows
  keep their real length.

The binary embeds the IANA database (`time/tzdata`), so results do not depend on the host.

**The engine** (`internal/availability`) is a pure function of the schedule, the rules, the
service, the current time and the busy intervals. A start time is offered when all of these
hold:

1. It lies on the slot grid, which starts at the beginning of each working window.
2. The appointment *and* its preparation and clean-up buffers fit inside one working window.
   Buffers never spill outside working hours or into a break.
3. It is at least the minimum notice away, and its date is within the booking window.
4. Its blocked time (appointment plus buffers) does not overlap the blocked time of any
   **pending or confirmed** appointment.

Each day also gets a status: `open`, `closed`, `fully_booked` (slots exist but are taken),
`no_times` (nothing fits, e.g. too late today), `past` or `too_far`. The service layer
(`service.AvailabilityService`) loads the data and calls the engine. It has no HTTP
dependencies, so the Phase 4 booking flow can reuse it.

**Concurrency-safe booking.** `AvailabilityService.Reserve` first checks that the requested
start is a slot the engine offers. `AppointmentRepository.CreateIfFree` then inserts the
appointment in a transaction:

1. It locks the business row (`SELECT … FOR NO KEY UPDATE`). Bookings for one business are
   therefore serialized, while other businesses are unaffected.
2. It re-checks for overlapping pending or confirmed appointments, then inserts the row.
3. As a final guarantee, the `appointments_no_overlap` **exclusion constraint** rejects
   overlapping blocked time within a business, no matter how rows are written. It uses a GiST
   index over a box built from the business ID and epoch seconds, so it needs only built-in
   operator classes (no `btree_gist` extension).

A losing request gets `ErrSlotUnavailable`. Tests race 20 goroutines for one slot against
PostgreSQL and check that exactly one booking wins. The customer booking UI arrives in Phase 4;
for now the public page `/businesses/{slug}/availability` shows the free times of each service.

### Migrations

`bookly migrate up|down|status` applies the numbered files in `migrations/`
(`NNNN_name.up.sql` / `NNNN_name.down.sql`):

- Each migration runs in its own transaction.
- A PostgreSQL advisory lock stops two processes from migrating at the same time.
- A SHA-256 checksum of every applied migration is recorded. Editing a migration after it has
  been applied is an error, so add a new migration instead.
- The server refuses to start while migrations are pending.

### Database schema

| Table | Purpose | Key constraints |
|-------|---------|-----------------|
| `users` | Accounts | Unique `email` (stored lower-case, enforced by a CHECK). `role` ∈ customer/business_owner/admin. `status` ∈ active/suspended. |
| `sessions` | Login sessions | Unique `token_hash` (32 bytes). FK `user_id → users` with `ON DELETE CASCADE`. Indexed `expires_at`. |
| `businesses` | Business profiles | FK `owner_id → users` with `ON DELETE RESTRICT`. Unique `slug` (validated format). `status` ∈ active/inactive/suspended. IANA `timezone`, ISO `currency`, category and logo file name formats, field length limits. Partial index on `lower(name)` for active businesses. |
| `services` | Services a business offers | FK `business_id → businesses` with `ON DELETE CASCADE`. Unique `(business_id, lower(name))`. Price 0–1,000,000.00, duration 5–720 min, buffers 0–240 min. |
| `business_images` | Gallery images | FK `business_id → businesses` with `ON DELETE CASCADE`. Unique random `filename`. `content_type` ∈ jpeg/png/webp. |
| `business_hours` | Weekly opening window per weekday | PK `(business_id, weekday)`. Minutes 0–1440 with start < end. Cascades with the business. |
| `business_breaks` | Recurring breaks | Weekday 0–6. Minutes 0–1440 with start < end. Label ≤ 60. |
| `business_closures` | Closed date ranges | `DATE` columns, `end_date ≥ start_date`, at most 366 days apart. Indexed by `(business_id, end_date)`. |
| `business_special_hours` | Opening windows on specific dates | `on_date DATE`. Minutes 0–1440 with start < end. |
| `appointments` | Bookings (created by the Phase 3 reservation service; UI in Phase 4) | FKs to business, service and customer, all `ON DELETE RESTRICT`. Snapshot of the service name, price, currency, duration and buffers. `TIMESTAMPTZ` start/end and blocked range. `status` ∈ pending/confirmed/rejected/cancelled/completed/no_show. **Exclusion constraint** against overlapping pending/confirmed blocked time per business. |

Businesses also have `min_notice_minutes` (0–43200), `max_advance_days` (1–730) and
`slot_interval_minutes` (5–240).

Every table has `created_at` and `updated_at` (`TIMESTAMPTZ`). A trigger keeps `updated_at`
current.

## Getting started

### Prerequisites

- Go 1.25 or newer
- PostgreSQL 14+, or Docker to run the bundled `docker-compose.yml`

### 1. Start PostgreSQL

```sh
make db-up        # docker compose: creates databases "bookly" and "bookly_test"
```

To use your own server instead:

```sql
CREATE ROLE bookly LOGIN PASSWORD 'change-me';
CREATE DATABASE bookly OWNER bookly;
CREATE DATABASE bookly_test OWNER bookly;   -- for integration tests
```

### 2. Configure

```sh
cp .env.example .env
# set APP_SECRET_KEY (openssl rand -hex 32) and the DB_* values
```

Configuration is read from environment variables. A `.env` file in the working directory is
loaded for convenience, but real environment variables always take precedence. If a required
variable is missing or invalid, the app exits with a message listing every problem.

| Variable | Required | Default | Notes |
|----------|----------|---------|-------|
| `APP_ENV` | | `development` | `production` enables Secure cookies, HSTS and JSON logs |
| `APP_PORT` | | `8080` | |
| `APP_BASE_URL` | | `http://localhost:8080` | Absolute URL |
| `APP_SECRET_KEY` | **yes** | | ≥ 32 characters |
| `LOG_LEVEL` | | `info` | debug, info, warn, error |
| `DB_HOST` / `DB_USER` / `DB_NAME` | **yes** | | |
| `DB_PORT` | | `5432` | |
| `DB_PASSWORD` | | empty | |
| `DB_SSLMODE` | | `disable` | Use `require`/`verify-full` for remote databases |
| `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS` | | `25` / `5` | |
| `SESSION_COOKIE_NAME` | | `bookly_session` | |
| `SESSION_DURATION` | | `24h` | Go duration, minimum `1m` |
| `SESSION_CLEANUP_INTERVAL` | | `1h` | |
| `SMTP_*` | | | Used from Phase 5 |
| `BUSINESS_IMAGE_DIR` / `MAX_UPLOAD_SIZE` | | `./uploads` / 5 MiB | Upload directory (created if missing; back it up) and per-image byte limit |

### 3. Migrate, create an admin, run

```sh
make migrate
go run ./cmd/bookly create-admin -email admin@example.com -name "Site Admin"
#   prompts for the password, or set BOOKLY_ADMIN_PASSWORD
make run
```

Open http://localhost:8080.

| URL | Access |
|-----|--------|
| `/` | Public landing page |
| `/register`, `/login` | Guests only (signed-in users are redirected) |
| `POST /logout` | Signed-in users |
| `/dashboard` | Redirects to your role's dashboard |
| `/dashboard/customer` | Customers |
| `/dashboard/business` | Business owners |
| `/admin` | Administrators |
| `/businesses?q=&category=&page=` | Public directory |
| `/businesses/{slug}` | Public business profile (active businesses only) |
| `/dashboard/businesses/new`, `/dashboard/businesses/{id}` | Business owners: create and manage a business, its services, logo and gallery |
| `/dashboard/businesses/{id}/schedule` | Business owners: working hours, breaks, closed dates, special hours and booking rules |
| `/businesses/{slug}/availability?service=&date=` | Public: free appointment times of a service on a date |
| `/uploads/{name}` | Uploaded images |
| `/healthz` | Health check: returns 200 when the database is reachable |

## Testing

```sh
make test               # unit and HTTP tests (no database needed)
make test-integration   # also runs PostgreSQL tests against bookly_test
```

- Integration tests read `BOOKLY_TEST_DATABASE_URL` and are skipped when it is unset.
- **They wipe that database's `public` schema.** As a safeguard, they refuse to run unless the
  database name contains `test`.

Test coverage:

| Area | Where |
|------|-------|
| Registration, validation, duplicate email (case-insensitive) | `service/auth_test.go`, `handlers/handlers_test.go`, `service/auth_integration_test.go` |
| Password hashing (salted, verify, 72-byte limit) | `auth/auth_test.go` |
| Login with correct and incorrect credentials, suspended accounts | `service/auth_test.go`, `handlers/handlers_test.go` |
| Logout | `service/auth_test.go`, `handlers/handlers_test.go` |
| Session expiration and cleanup | `service/auth_test.go`, `handlers/handlers_test.go`, `jobs/jobs_test.go` |
| Unauthorized dashboard access | `handlers/handlers_test.go`, `middleware/middleware_test.go` |
| Role-based access matrix (all roles × all dashboards) | `handlers/handlers_test.go`, `middleware/middleware_test.go` |
| Open-redirect protection, cookie flags, security headers | `handlers/handlers_test.go`, `middleware/middleware_test.go` |
| Repositories, constraints, cascades, triggers | `repository/repository_test.go` |
| Migration round trip and checksum verification | `database/*_test.go` |
| Configuration loading and validation | `config/config_test.go` |
| Business ownership: other owners get 404 and nothing changes (service, SQL and HTTP layers) | `service/business_test.go`, `service/catalog_test.go`, `repository/catalog_test.go`, `handlers/business_test.go` |
| Business create/edit/validation, slugs, activate/deactivate, suspension | `service/business_test.go`, `handlers/business_test.go` |
| Service create/edit/deactivate/delete, validation, duplicate names | `service/catalog_test.go`, `handlers/business_test.go`, `repository/catalog_test.go` |
| Directory search, category filter, pagination, LIKE escaping, inactive hiding | `service/directory_test.go`, `repository/catalog_test.go`, `handlers/directory_test.go` |
| Image upload validation, storage and serving | `storage/images_test.go`, `service/business_test.go`, `handlers/business_test.go` |
| Phase 2 migrations roll back and re-apply | `database/migrate_integration_test.go` |
| Availability engine: normal days, breaks, buffers, durations, slot interval, bookings and overlapping bookings, fully booked days, closures (overlapping), special hours, minimum notice, booking window, past dates, time zone boundaries, DST spring-forward and fall-back, midnight windows | `availability/availability_test.go` |
| Schedule settings validation and ownership | `service/schedule_test.go`, `handlers/schedule_test.go` |
| Availability service, reservations, snapshots, concurrent reservations | `service/availability_test.go`, `service/availability_integration_test.go` |
| Schedule and appointment repositories, exclusion constraint, concurrent bookings against PostgreSQL | `repository/schedule_test.go` |
| Public availability page and schedule pages | `handlers/schedule_test.go`, `render/render_test.go` |
| Phase 3 migrations roll back and re-apply | `database/migrate_integration_test.go` |

## Development

```sh
make fmt vet       # gofmt + go vet
make check         # fmt, vet and the full test suite
make build         # bin/bookly
```

Production deployment (Nginx, systemd, TLS, backups) will be documented in Phase 10.
