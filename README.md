# id

Fast unique int64 IDs for distributed Go services.

Each instance reserves a range of IDs in the database (one `nextval` per range)
and hands them out from memory: ~14 ns per ID, 0 allocations. If the database is
unavailable, IDs fall back to snowflake.

```
go get github.com/angels-you/id
```

## Usage

```go
db := id.NewPostgres(node, pool) // node: 0..1023, unique per running instance

accounts := db.New("accounts", 1000) // name, range size
messages := db.New("messages", 100000)

accounts.Int()    // 1
accounts.Uint()   // 2
accounts.String() // "3"
```

```go
type Generator interface {
	Int() int
	Uint() uint
	String() string
}
```

Generators are safe for concurrent use. Create them once, e.g. at startup.

## How it works

- Each sequence is a native PostgreSQL `SEQUENCE` named `ids_<name>`, created on
  first use with `INCREMENT BY step`. The database user needs `CREATE` on the schema.
- One `nextval` reserves `[v, v+step-1]` for this instance. Instances never get
  overlapping ranges; the range size is taken from the database, so a different
  `step` in another instance is safe.
- IDs start at 1 and increase, with gaps: unused IDs of a range are lost on restart.
- Sequences are independent: `accounts` and `messages` each start at 1.
- `name`: 1–50 chars of `[a-z0-9_]`; `step > 0`. Invalid values panic in `New`.

### Fallback

If PostgreSQL fails (or doesn't answer within 1 s) when a range runs out, the
generator returns snowflake IDs and retries the database at most once per second.

- Snowflake IDs are always `>= 1<<62`; sequence IDs are always `< 1<<62`, so they
  never collide.
- Layout: `1 bit flag | 41 bits ms since 2026-01-01 | 10 bits node | 11 bits counter`.
- `node` must be unique among running instances.
- Fallback IDs are large and not ordered with sequence IDs.

Snowflake can also be used alone: `id.NewSnowflake(node)`.

## Choosing a step

Bigger step = fewer database round-trips, larger gaps on restart. One reservation
costs ~0.3 ms, amortized over `step` IDs.

| step    | cost per ID with DB |
| ------- | ------------------- |
| 100     | ~3 µs               |
| 1 000   | ~0.3 µs             |
| 100 000 | ~23 ns              |

## Requirements

- The pool must point to a writable primary.
- After restoring from a backup or failover, make sure sequences have not rolled
  back below already issued IDs (e.g. `SELECT setval('ids_accounts', <max id>)`).
- When adopting existing tables, initialize each sequence above the current
  maximum ID before first use.

## Tests

```
go test -race ./...                                       # unit tests
ID_TEST_POSTGRES=postgres://user:pass@localhost/db go test -race ./...  # + PostgreSQL
go test -bench=. -benchmem ./...
```
