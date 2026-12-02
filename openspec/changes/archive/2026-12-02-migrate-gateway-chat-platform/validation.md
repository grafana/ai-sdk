## Verification

- [Required post-retirement race](https://github.com/grafana/ai-sdk/actions/runs/46971153766/job/143786030245):
  actual checkout `3f6dde8858d8ffcc7d8c8da30606ad301d1d482c` (PR head
  `788130137f4ba8852596b74129c76a960448cbaa`). General race tests and the frozen
  filtered install passed; the full inbound verifier accepted 42/42 rows. No
  standalone step ran.
- [Chat migration ledger](../../../../test/conformance/CHAT-MIGRATION.md) records
  assertions, pre-retirement shadow and dual enforcement evidence, the
  missing-row witness, and rollback.
- Report-schema probe: the verifier accepted all 42 Chat rows plus the 16
  Messages rows from the separate
  [Messages evidence](https://github.com/grafana/ai-sdk/actions/runs/46952095675/artifacts/15644363286).
  This assembled report only checks that the inventory is extensible, not that
  the two stacks ran together. It is not candidate runtime evidence.
