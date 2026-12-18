# OpenAI text-format differential

Synthetic provider requests compared with the registered `@ai-sdk/openai` package.
These are not recorded API events and do not establish live cache behavior.

Regenerate from the repository root:

```sh
mise exec -- pnpm --dir test/conformance/tools exec tsx generate.mts --scenario openai-text-formats
```

The generator checks its installed package against `upstream.yaml`. The snapshot
projects only input, text, prompt_cache_options, temperature and top_p; metadata
compares the response ID and cache diagnostics. Other request defaults are outside
this focused contract. Errors compare rejection before dispatch, not error wording.
