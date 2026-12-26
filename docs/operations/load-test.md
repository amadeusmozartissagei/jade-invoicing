# Load test

What one API server can take, and what gives way first. Decided in [ADR 0027](../adr/0027-operations.md), O8.

**In short.** With the network of production, one server answers about 140 reads a second. Then its four database connections are all busy. Issuing stops earlier, at about 20 invoices a second **for one number series**, because numbers without gaps are given out one after the other. More servers help reads. They do not help one series.

## How to run it

```bash
bash scripts/local-db.sh start
cd apps/api
export TEST_DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:44322/postgres
go run ./internal/loadtest -rates 100,200,400,800 -for 5s               # without a network
go run ./internal/loadtest -rates 10,20,50,100,150 -for 5s -rtt 1.5ms   # with one
```

The program starts the real API in its own process and creates a tenant with 200 issued invoices. It refuses a database on another machine, so it cannot reach production.

Requests start at a fixed rate, whether or not the earlier ones have their answers. A time counts from the moment a request should have started. So a server that falls behind shows it.

## Measured on 2026-12-27

- **Machine:** a laptop with an Intel Core i7-12700H (20 threads), 16 GB of memory, Windows 11, and native Postgres 17. The API, the database, and the load all ran on it.
- **Settings:** 4 database connections, as in production. Each rate ran for 5 seconds. There were no errors.
- **Not included:** Vercel, TLS, Supabase's connection pooler, and rendering files.
- **Left out of the tables:** reading and listing at 200 a second without a network, and at 10 and 20 a second with one. The server kept up in all of them.

### Without a network

| Operation | Statements | Asked/s | Done/s | p50 | p95 | p99 |
|---|---|---|---|---|---|---|
| Read one invoice | 12 | 100 | 100 | 5.8 ms | 6.7 ms | 8.0 ms |
| | | 400 | 400 | 4.4 ms | 5.5 ms | 7.0 ms |
| | | 800 | 799 | 4.6 ms | 5.7 ms | 10.7 ms |
| List 25 invoices | 12 | 100 | 100 | 8.8 ms | 10.9 ms | 12.7 ms |
| | | 400 | 399 | 9.6 ms | 12.0 ms | 13.1 ms |
| | | 800 | **442** | 2,154 ms | 3,868 ms | 4,013 ms |
| Create a draft and issue it (2 requests) | 60 | 100 | 100 | 29.6 ms | 43.4 ms | 76.7 ms |
| | | 200 | **115** | 1,839 ms | 3,586 ms | 3,678 ms |

### With the network of production

In production each statement travels from Vercel to Supabase and back, in 1 to 2 ms (measured, [ADR 0003](../adr/0003-background-jobs-on-free-tier.md)). A request keeps its connection and its locks for that time. The test adds 1.5 ms to each statement. Because of the timer of Windows it was about 2 ms.

| Operation | Asked/s | Done/s | p50 | p95 | p99 | Requests that waited for a connection |
|---|---|---|---|---|---|---|
| Read one invoice | 50 | 50 | 32.2 ms | 36.5 ms | 149.1 ms | 3% |
| | 100 | 100 | 31.6 ms | 35.2 ms | 36.8 ms | 0% |
| | 150 | **143** | 142.4 ms | 257.1 ms | 269.8 ms | 99% |
| List 25 invoices | 50 | 50 | 34.7 ms | 40.9 ms | 42.3 ms | 0% |
| | 100 | 99 | 32.7 ms | 37.4 ms | 39.4 ms | 0% |
| | 150 | **132** | 387.8 ms | 682.8 ms | 699.1 ms | 99% |
| Create a draft and issue it (2 requests) | 10 | 10 | 161.4 ms | 182.3 ms | 210.9 ms | 0% |
| | 20 | 20 | 172.3 ms | 180.4 ms | 182.2 ms | 0% |
| | 50 | **20** | 4,238 ms | 7,163 ms | 7,350 ms | 99% |

A row with a bold number fell behind. Its times only say how long the queue was after 5 seconds.

## What gives way first

**Reads: the four connections.** A read holds one for about 28 ms, so four of them allow about 143 reads a second. That is what was measured. The processor had little to do.

More connections for each server would not help much. Supabase's pooler takes 200 clients on the Free plan and runs 15 transactions at once ([compute sizes][compute]). Four servers are enough to fill that.

**Issuing: the lock on the number series.** With 16 connections instead of 4, the test issued 23 invoices a second instead of 20. So the connections are not the reason. Taking a number locks the series until the transaction ends, and 16 more statements follow, `commit` included. At 2 ms each, plus the time of the database, the lock is held for about 44 ms.

That lock is what makes numbers gapless (ADR 0016, I1). Other tenants and other series are not affected.

## What follows

Nothing was changed. The free plan's 1,000,000 calls a month are 0.4 a second on average, so the quota ends long before the server does.

If it ever mattered, in this order:

1. **Send fewer statements after the number is taken.** Six of the 16 only read the document back for the answer. As one statement they would give about 30 invoices a second for each series.
2. **Send the reads of one request together** (`pgx.Batch`). A `GET` makes 12 round trips and needs about four.
3. **Use several number series.** The API supports it (ADR 0025), and German law allows it ([germany-e-invoicing.md](../domain/germany-e-invoicing.md)).

[compute]: https://supabase.com/docs/guides/platform/compute-and-disk
