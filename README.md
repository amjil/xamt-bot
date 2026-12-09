# xamt-bot (Go)

Xamt webhook ingestion and event processing: HTTP intake, signature verification, a SKIP LOCKED worker pool, and Nomio Review delivery.

## Quick start

```bash
# Or use the local script (migrate + register + serve)
./run.sh
```

Manual steps:

```bash
go mod tidy
go build -o bin/xamt-bot ./cmd/xamt-bot

export DATABASE_URL="postgres://amjil@localhost:5432/xamt_bot_dev?sslmode=disable"
./bin/xamt-bot migrate
./bin/xamt-bot serve
```

## Migrations

By default, `migrate` applies `migrations/001_init.sql` (includes `updated_at` prune indexes).

If an existing database is missing those indexes, apply:

```bash
./bin/xamt-bot migrate -file migrations/002_prune_indexes.sql
```

Apply a specific SQL file:

```bash
./bin/xamt-bot migrate -file migrations/001_init.sql
```

## Data pruning

`serve` enables background pruning by default. You can also run a one-shot prune:

```bash
./bin/xamt-bot prune
```

### Environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `PRUNE_ENABLED` | `true` | Enable background pruning inside the `serve` process |
| `PRUNE_INTERVAL_MINUTES` | `60` | Prune schedule interval (minutes) |
| `PRUNE_BATCH_SIZE` | `1000` | Max rows deleted per batch |
| `PRUNE_RETENTION_DAYS` | `7` | Global default retention (days) |
| `PRUNE_EVENT_RETENTION_DAYS` | inherits global | Retention for `event_inbox` |
| `PRUNE_LOG_RETENTION_DAYS` | inherits global | Retention for `bot_execution_logs` |
| `PRUNE_OUTBOUND_RETENTION_DAYS` | inherits global | Retention for `outbound_requests` |

Example (keep audit logs for 30 days, other tables for 7):

```bash
export PRUNE_LOG_RETENTION_DAYS=30
./bin/xamt-bot serve
```

Disable background pruning:

```bash
export PRUNE_ENABLED=false
./bin/xamt-bot serve
```

## Tests

```bash
# Dependencies and static checks
go mod tidy
go vet ./...

# Unit tests (no DB required; integration tests Skip without TEST_DATABASE_URL)
go test -race -count=1 ./...

# Full integration tests (requires a local Postgres test database)
TEST_DATABASE_URL="postgres://amjil@localhost:5432/xamt_bot_test?sslmode=disable" \
  go test -v -race -count=1 ./...

# Store / prune integration tests only
TEST_DATABASE_URL="postgres://amjil@localhost:5432/xamt_bot_test?sslmode=disable" \
  go test -v -race -count=1 ./internal/store/
```

## Subcommands

| Command | Description |
| --- | --- |
| `serve` | Start HTTP + worker (optional background prune) |
| `migrate` | Apply SQL migrations |
| `register` | Register / update bot_instances |
| `prune` | Manually prune expired rows once using retention settings |
