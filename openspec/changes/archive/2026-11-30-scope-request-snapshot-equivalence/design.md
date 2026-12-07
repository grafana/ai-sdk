## Reference and boundaries

The generation baseline for these request expectations was Vercel commit `0411a13df36b20bf6c67c82c1056e99d0e48257b` (`ai@7.0.183`, `@ai-sdk/anthropic@4.0.110`, `@ai-sdk/openai@4.0.125`). Pinned offline replay showed that old snapshots stored parsed objects instead of outbound tool-result strings. It also exposed different ordering of test inputs. The fixture tools now build declarations in logical-name order, matching Go's ToolSet order, and order top-level fields of synthetic mock objects before execution. No request arrays or strings are rewritten by the writer.

## Comparison

Compare one decoded JSON document: objects are unordered, arrays are ordered, and strings are exact. Anthropic Messages has two comparison-only exceptions: user tool-result scalar text and an identical bare text block use the [same shorthand](https://platform.claude.com/docs/en/agents-and-tools/tool-use/handle-tool-calls); hosted web search result age can be null or omitted, consistent with the pinned adapter's nullish age schema. Neither rule touches captured or stored requests.

No provider runtime, input recordings/imports, duplicate-member policy, or native JavaScript number representation changes.
