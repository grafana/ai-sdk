## Context

On main runs 50315516712, 50317555486 and 50320583720, the short race step took 313–406 seconds, the Chat Completions contracts 56–60 seconds and the Responses contracts 13–14 seconds. On run 50317555486, the short Gateway invocation took about 215 seconds of the 318-second step; ProviderWire and the internal Gateway tests each reported about 40 seconds of package execution. Local uncached package timings identified the same two packages as the slowest Gateway tests.

## Decisions

- Schedule SDK and stream-path modules, the Gateway `pkg` tree, other Gateway packages, and the official contract commands on four independent runners. Put the short Responses codec packages in the contracts shard too: this retains both existing invocations without splitting ownership of the same packages.
- Compare the package assignments against the original module-wide `go list` inventory under the race build flags. Compare the workflow matrix with the runner's assignments in the structural workflow tests.
- Keep the `race` status successful only when all selected shards pass, or when source work is deliberately omitted for a confirmed narrative-only pull request. Classification failure still selects source validation.
- Use independent weekly build keys, with the existing compatible race seed as a fallback. Only canonical main can save these seeds. Run Go race tests with `-count=1` so restored build caches never substitute old test results.

## Trade-offs

Some shared Go code may compile on more than one runner. The trade is additional runner setup for a shorter critical path. Hosted PR timings, not local package durations, establish the actual wall time.
