## 1. Independent publication

- [x] 1.1 Separate the producer transaction from the authorized OTLP publication loop.
- [x] 1.2 Verify recovery with an idle stack and a replacement process using MySQL and Mimir.

## 2. Distributed ownership

- [x] 2.1 Assign stable shards and enforce renewable per-shard ownership.
- [x] 2.2 Test multiple owners, loss of authority and recovery.

## 3. Host configuration

- [x] 3.1 Configure safe store selection and shutdown, including the single-process default.
- [x] 3.2 Document configuration, deployment boundaries and failure behavior.
- [x] 3.3 Run module checks and race-enabled integration tests.
