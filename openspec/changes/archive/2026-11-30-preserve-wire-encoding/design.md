## Decisions

- The pinned LanguageModelV4 types and UI history consumers define field presence, not JSON member order. Keep tagged local UI parts and string-valued unary tool-call input. Leave legacy readers and strict HTTP ProviderWire alone.
- Keep raw object members for Bedrock and Compatible request spreads. The pinned Bedrock request spreads provider fields after built-ins before inserting an active tool configuration. The pinned Compatible converter spreads prompt metadata last except for a generated Google thought signature's `extra_content`.
- JSON embedded in Compatible prompt extensions is already opaque. Preserve nested numbers as provided by Go instead of forcing JavaScript's binary64 representation onto JSON that did not come from JavaScript. Retain ordinary object decoding (including last-member-wins) while decoding extension numbers with `UseNumber`. This does not recover precision already lost by a caller or change top-level provider options.
