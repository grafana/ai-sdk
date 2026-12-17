# Design

## Context

Packaged rows have a wall-clock window for Docker log retrieval, not elapsed phase observations. In archived inbound rows the sum of `totalMs - fixtureStartupMs - hostStartupMs - clientMs` was about 60 seconds over 30 rows; those fields cannot attribute the remainder to teardown or comparisons.

## Goals / Non-Goals

- Separate the current operations on the row artifact path using the harness's monotonic clock.
- Do not time shared packaged setup or teardown as row work, add a new row total, attribute host/plugin exit time separately, or change existing evidence and report paths.
- Do not time the inbound failure-only read of buffered host logs. Background stderr collection overlaps host activity.

## Decisions

- For `sdkChildMs`, use the existing successful spawn event through the command's settlement after close. This includes process startup/exit within that observed interval, transport, and stdio; it excludes capture decoding and continuation logic. Inbound sums spawned intervals across turns. `clientMs` already contains those intervals.
- Packaged `replayActivateMs` and `replayDeactivateMs` time the existing control round trips, including encoding/returning evidence. `comparisonMs` and `dockerLogsMs` time the existing comparator invocation and log fetch. The wall-clock log window is unchanged.
- Inbound `hostTeardownMs` covers the returned host's close, including process wait, stdio drain, and race checks. `replayTeardownMs` covers local deactivation and close. `comparisonMs` covers the native and SDK evidence checks when at least one has evidence. Failed-startup cleanup internal to the host starter is not observed as a returned host's close.
- Keep the existing inbound clock boundaries and error handling. Use settlement to record durations without requiring success. Do not add fields for operations that never ran or change any decision based on timings.

## Risks / Trade-offs

These are observations of elapsed harness operations, not CPU measurements or a complete decomposition of total time. Leftover time remains unattributed. Old artifacts without these fields remain readable and timing is not a gate.
