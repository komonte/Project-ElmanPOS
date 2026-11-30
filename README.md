# ElmanPOS

**Point of sale and stock control for a real corner store in Argentina, built with Go, PostgreSQL and htmx.**

My father runs a small, busy minimarket. He needed a till that scans fast, never lets the stock drift from what was actually sold, and tells him at the end of the day whether the cash in the drawer adds up. Off-the-shelf options were either too expensive or did not fit how a neighbourhood *almacén* works, with sales on account (*fiado*), cigarettes sold by the unit, cheese sold by weight, and an inflation rate that changes prices every week. So I built one.

It is a single Go binary that serves server-rendered pages to the store's PC and to any phone or tablet on the local network. It is not a demo: it is going into use at the store.

<p align="center">
  <img src="docs/screenshots/pos.png" alt="The sell screen: a cart with scanned items, the total and the payment buttons" width="800">
</p>

## What it does

**At the till (cashier)**
- Scan-first sell screen: the search box always has focus, so scan, scan, Enter, type the cash handed over, Enter. Shows the change.
- Mixed payments (cash, debit, credit, transfer, QR, on account) and an optional rounding of the cash part to a multiple of $10, $50, $100, $500 or $1,000.
- Items sold by unit, by weight (kg, 3 decimals) or at an open price, plus combos ("pack of 20" drawing stock from the loose units).
- Non-fiscal 80 mm receipt, printed from the browser.
- Open the register with a float, then a blind close: the cashier counts first and the system shows the difference afterwards.
- Sales on account to a customer, and collecting those debts later.

**Back office (stock clerk)**
- Catalog with several barcodes per product, categories with their VAT rate, brands and suppliers.
- Purchase reception: stock in by batch with expiry date, new costs recalculate the average cost and suggest a sale price.
- Stock counts by shelf sector, from the phone or by importing a CSV, with a review step before anything is adjusted.
- Known exits (own use, breakage, expired goods) with a reason.

**Management (admin)**
- Prices and costs history, products without a price, combo recipes.
- Reports: sales by period and payment method, cash and margin, restock list, expiring soon, debtors, cash rounding, items sold without stock or without being registered.
- Stock page valued at cost and at sale price.
- Returns of any past sale (partial or full, back to the shelf or as shrinkage) and voids within the open session.
- Users with three roles, an audit trail of who did what, and a *startup mode* for the first weeks, when the shop sells before the initial count is finished.
- Spanish and English UI.

<table>
  <tr>
    <td><img src="docs/screenshots/cash-close.png" alt="Register close: what was counted against what was expected, per payment method"></td>
    <td><img src="docs/screenshots/stock.png" alt="The stock page, valued at cost and at sale price"></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/sales-report.png" alt="Sales report for the last 7 days, by payment method"></td>
    <td><img src="docs/screenshots/restock.png" alt="Restock list: products at their reorder point, grouped by supplier"></td>
  </tr>
</table>

## Engineering highlights

The interesting part is not the screens but making sure the numbers can be trusted:

- **Atomic sales.** A checkout is one transaction: it locks the open register session, then every product and component row **in ascending id order** (so two registers cannot deadlock), checks stock for the whole cart, allocates batches FIFO by expiry, writes the sale, payments and stock movements, and commits. Either all of it happens or none of it does.
- **Append-only stock ledger.** Every change to stock is a row in `stock_movements`; a database trigger rejects `UPDATE` and `DELETE` on it. The current balance is a cache that must always equal the sum of the ledger, and there are queries that check it.
- **Snapshots, not references.** A sale line copies the price, the VAT rate and the cost at the moment of sale, so editing a price never rewrites history. Prices and costs are insert-only too.
- **Money as decimals.** `NUMERIC` in Postgres and decimal types in Go: no floats anywhere near a peso.
- **Permissions, not roles, in the code.** Routes, menus and buttons ask "can this user void?", and a single table maps roles to permissions. The check runs on the server; hiding a button is only cosmetic.
- **Tests against a real database.** About 480 Go tests. Store and use-case tests run on PostgreSQL inside a transaction that is rolled back at the end, and template tests compare the exact rendered HTML.
- **A real catalog.** An import pipeline cleans Argentina's public SEPA price dataset into a catalog of about 65,000 products with EAN-13 barcodes.
- **Built for a shared network.** HTTPS with a local certificate, sessions stored in Postgres, login throttling, the database bound to localhost only, and nightly backups with a restore test.

## Tech stack

| | |
|---|---|
| Backend | Go 1.26, standard library `net/http` router, `database/sql` + `lib/pq`, `shopspring/decimal` |
| Frontend | Server-rendered `html/template`, [htmx](https://htmx.org), Tailwind CSS v4, a little vanilla JS |
| Database | PostgreSQL 16 (Docker), migrations with [golang-migrate](https://github.com/golang-migrate/migrate) |
| Tooling | Make, Docker Compose, systemd timer for backups, Playwright for screenshots |

No JavaScript framework and no build step besides Tailwind: the server returns HTML, and htmx swaps fragments of it.

## Architecture

```
backend/
├── cmd/api/            entry point, routes, server, `passwd` subcommand, static files
└── internal/
    ├── model/          domain types and validation
    ├── store/          SQL, one store per table (explicit queries, no ORM)
    ├── service/        generic CRUD service for master tables
    ├── usecase/        business flows: sales, purchases, stock counts, costs, customers…
    ├── transport/      HTTP: auth middleware, permissions, JSON API, and web/ (pages and htmx fragments)
    └── i18n/           Spanish and English translations
db/
├── migrations/         schema, versioned
└── seed.sql            development data
```

Dependencies only point inwards: `transport` → `usecase` / `service` → `store` → database. Simple master tables (brands, taxes, suppliers…) share a generic `Service[T]` and `ResourceHandler[T]`; anything with real business rules gets its own use case. The reasoning behind each decision is in [`docs/architecture.md`](docs/architecture.md).

## Running it locally

You need Go 1.26 (see `mise.toml`), Node and npm (for Tailwind), Docker with Compose, [golang-migrate](https://github.com/golang-migrate/migrate) built with Postgres support, and `psql`.

```sh
cp .env.example .env          # the defaults work for development
cd backend && npm install && cd ..
make db-reset                 # create the database, run migrations, load the seed
make build                    # CSS + backend/bin/elmanpos
make passwd U=admin           # seed users (admin, cajero, stock) have no password yet
cd backend && ./bin/elmanpos  # http://localhost:8080
```

`make help` lists everything else. The main ones:

| Command | What it does |
|---|---|
| `make dev` | Start Postgres, build the CSS and run the server |
| `make test` | Run all tests (they write into the `.env` database, inside rolled-back transactions) |
| `make check` | Reset the database, build, vet and test |
| `make psql` | Open a shell on the database |
| `make db-stop` | Stop Postgres and keep the data (`db-down` deletes it) |

To install migrate: `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest` (run it outside the repo, and make sure `~/go/bin` is on your `PATH`).

## Deploying at the store


The store's network is shared with the household and with guests, so the app must be served over **HTTPS**: otherwise the login password travels unencrypted. The server does it by itself with `TLS_CERT_FILE` and `TLS_KEY_FILE` (both or neither; without them it serves plain HTTP, for development only).

With [mkcert](https://github.com/FiloSottile/mkcert), on the store's PC:

```sh
mkcert -install                                   # creates a local certificate authority and trusts it here
mkcert -cert-file elmanpos.pem -key-file elmanpos-key.pem 192.168.0.10 elmanpos.local localhost 127.0.0.1
```

Use the PC's real LAN IP (and/or name). Then, in `.env`:

```sh
TLS_CERT_FILE=/path/to/elmanpos.pem
TLS_KEY_FILE=/path/to/elmanpos-key.pem
```

and open `https://192.168.0.10:8080`. Every other device that uses the app (a second PC, a phone for stock counts) must trust the same authority: copy `rootCA.pem` from `mkcert -CAROOT` and install it there. **Never copy `rootCA-key.pem`**: with it anyone can make certificates the store's devices trust. The certificate files are git-ignored.

If only the store's PC uses the app, `LISTEN_HOST=127.0.0.1` keeps it off the network entirely.

### The database stays on the store's PC

`docker-compose.yml` publishes Postgres on `127.0.0.1` only: the other devices reach the data through the app, never straight to the database. Docker bypasses the host firewall (`ufw`), so that bind address is the only lock; do not change it back to `5432:5432`.

On the store's PC, `.env` gets a new database name (not `elman_u`, not `elman_demo`) and a long password of its own: `elman_u_dev` is the development one. Postgres reads `DB_PASSWORD` only when the volume is created; to change it later, also run `ALTER USER <user> PASSWORD '...'` inside the database.

Also set `ELMAN_ENV=store` in the root `.env`. Some make targets delete the database (`db-down` and `db-reset` remove the Docker volume) or write test rows into the `.env` database (`test`, `check`), and sales and stock movements can never be deleted. With `ELMAN_ENV=store` those targets refuse to run. To stop Postgres without losing anything: `make db-stop`.

### Backups

Sales, stock and costs cannot be rebuilt if the disk dies, so the store's PC copies the database every night:

```sh
make backup         # a copy now: before an update, after the initial count
make restore-test   # restore the newest copy into a throwaway DB and compare row counts
```

`scripts/backup.sh` writes `pg_dump -Fc` to `BACKUP_DIR` (default `~/elmanpos-backups`): `daily/` keeps 14 days, `monthly/` keeps the first copy of each month for good. Each copy is checked with `pg_restore --list` before it counts. With `BACKUP_OFFSITE` set (a synced folder, a mounted drive) every new copy also goes there; if that folder is missing the script fails, so the timer shows it. A copy that stays on the same disk is not enough: take one away at least once a week.

Every night at 23:30 with systemd (edit the paths and the user, a member of the `docker` group, first):

```sh
sudo cp scripts/systemd/elmanpos-backup.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now elmanpos-backup.timer
systemctl list-timers elmanpos-backup.timer   # next run
journalctl -u elmanpos-backup                 # what each run did
```

Run `make restore-test` once after setting it up, and again every few months. To bring a copy back for real, stop the app first, then `pg_restore --clean --if-exists -d <db>` from inside the container.

### First login

Every page asks for a username and password. The seed users (`admin`, `cajero`, `stock`) have no real password yet: set one from the store's PC, then log in with it.

```sh
make passwd U=admin    # asks twice, hidden; at least 8 characters
```

After that, the admin manages everyone on the **Users** page: create users, change a name or role, deactivate (they are out at once) or reactivate, and reset a password. The command is still there for when no admin can log in; both close that user's open sessions. Five failed logins in a row lock a username for 5 minutes. Details in `docs/03-flows-and-transactions.md`, F-13.


## Documentation

The design was written down before the code, and kept up to date as it changed:

| Doc | About |
|---|---|
| [`01-domain-and-requirements`](docs/01-domain-and-requirements.md) | Scope, roles and the business rules that must never break |
| [`02-data-model`](docs/02-data-model.md) | Tables, constraints and why they look the way they do |
| [`03-flows-and-transactions`](docs/03-flows-and-transactions.md) | Every flow (sale, purchase, count, close…) step by step, with its transaction |
| [`04-manual-sql-testing`](docs/04-manual-sql-testing.md) | SQL scripts that check the schema, the flows and the ledger invariants |
| [`05-i18n`](docs/05-i18n.md) | How translations work and how to add a language |
| [`06-catalog-import`](docs/06-catalog-import.md) | Building the catalog from the SEPA dataset |
| [`architecture`](docs/architecture.md) | Architecture decision records and working protocols |

## Status

The MVP is feature-complete and being tested before it goes into daily use at the store. Deliberately left out for now: AFIP electronic invoicing (receipts are internal only), card terminal integration, multiple stores or registers, and promotions.

Built by [Kevin Omonte](https://github.com/komonte) for my father's store.
