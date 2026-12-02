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
db := id.NewPostgres(node, pool) // node: 0..255, unique per running instance

accounts := db.New("accounts", 1000) // name, range size
messages := db.New("messages", 100000)

accounts.Int()    // 1
accounts.Uint()   // 2
accounts.String() // "28wrrf2xuq8" (ID 3, see below)
```

Sequence names in storage get a prefix, `remid_` by default
(`accounts` → `remid_accounts`). Set it before creating generators:

```go
db := id.NewPostgres(node, pool).Prefix("myapp_") // "" for no prefix
```

```go
type Generator interface {
	Int() int
	Uint() uint
	String() string
	Parse(string) int // ID of a String() value; 0 if invalid
}
```

Generators are safe for concurrent use. Create them once, e.g. at startup.

All IDs are `<= 2^53-1` (`id.MaxSafe`), so they are exact as JavaScript numbers
and in JSON parsed by JS, as well as in `bigint`/`jsonb`.

## String IDs

`String()` returns an 11-char `[1-9a-z]` string (no `0`) instead of digits. The ID is
shuffled by a keyed reversible permutation, so neighbouring IDs look unrelated
and the count of records is hidden:

```go
id.SetKey(os.Getenv("ID_KEY")) // once at startup, same on all instances

accounts.String()        // e.g. "19yify2h1wn"
accounts.Parse("3x1i1ltae4r") // 1 (0 if invalid)
id.Parse("3x1i1ltae4r")  // 1, nil
id.Format(1)             // "3x1i1ltae4r"
```

- Set your own key: the default (`id.DefaultKey`) is public.
- Never change the key: old strings would parse to other IDs.
- This is obfuscation, not encryption; don't rely on it for access control.

## How it works

- Each sequence is a native PostgreSQL `SEQUENCE` named `<prefix><name>`, created on
  first use with `INCREMENT BY step`. The database user needs `CREATE` on the schema.
- One `nextval` reserves `[v, v+step-1]` for this instance. Instances never get
  overlapping ranges; the range size is taken from the database, so a different
  `step` in another instance is safe.
- IDs start at 1 and increase, with gaps: unused IDs of a range are lost on restart.
- Sequences are independent: `accounts` and `messages` each start at 1.
- `name` and prefix: `[a-z0-9_]`, together at most 63 chars, not starting with a
  digit; `step > 0`. Invalid values panic.

### Fallback

If PostgreSQL fails (or doesn't answer within 1 s) when a range runs out, the
generator returns snowflake IDs and retries the database at most once per second.

- Snowflake IDs are always `>= 1<<52`; sequence IDs are always `< 1<<52`, so they
  never collide.
- Layout: `1 bit flag | 40 bits ms since 2026-01-01 | 8 bits node | 4 bits counter`
  — valid until 2060, up to 16 000 IDs/s per node (it waits for the next ms
  rather than running ahead of the clock).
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
  back below already issued IDs (e.g. `SELECT setval('remid_accounts', <max id>)`).
- When adopting existing tables, initialize each sequence above the current
  maximum ID before first use.

## Tests

```
go test -race ./...                                       # unit tests
ID_TEST_POSTGRES=postgres://user:pass@localhost/db go test -race ./...  # + PostgreSQL
go test -bench=. -benchmem ./...
```
