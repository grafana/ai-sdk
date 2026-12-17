## Context

The mounted lane already obtains full results from the pinned Go and Node SDKs, then checks the Gateway's native requests and responses. Its fixture continuations deliberately project history to the smallest supported shape.

## Decisions

- Keep the fixture continuations and response checks intact. Probe each next request independently so one rejected turn cannot mask a later turn. Obtain the preceding assistant objects from direct SDK replay of the same recording and keep the fixture-owned tool results.
- Use the returned Chat message unchanged and the returned Messages content unchanged inside its request role/content envelope. Send the raw history through the official Go SDK where a typed request re-encoding could prune unknown SDK fields.
- Exercise stable settings and representative history variants against existing mounted hosts. Validate Chat samples against the pinned published request schema and type-check Messages samples against the pinned official SDK request types. These tests check the translated native request, not whether reused response bytes satisfy a different request's output settings.
- Treat a named product defect differently from an intentional support boundary. Neither an unexpected pass nor a different failure can silently stand in for a named failure.
