## 1. Catalog resource and editor

- [ ] 1.1 Add the optional kind field and regenerate schema and types.
- [ ] 1.2 Add the catalog editor switch and verify false survives API and mounted UI round trips.

## 2. Gateway recording

- [ ] 2.1 Recognize only the authenticated named-catalog CLI capture marker and keep it out of backend requests.
- [ ] 2.2 Skip customer model recording for allowed calls while retaining authorized catalog counters and operator telemetry.
- [ ] 2.3 Verify unary and streaming behavior and the unaffected paths.

## 3. Documentation and checks

- [ ] 3.1 Update the catalog guide, architecture and glossary.
- [ ] 3.2 Run relevant Gateway, frontend and parity checks, then archive the change.
