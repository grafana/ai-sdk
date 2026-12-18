## Decision

Use ordinary JSON fields with variant-specific conversion where Go stores a different representation. System content reads a string, tool-result output reads its selected value, and generated tool-call input reads the exact inner string. Prompt input stays a JSON value. Stream reads project flat source fields and the canonical error field into Go types, and use the canonical response ID, file and result fields.

Tagged file validation still prevents conflicting current payloads from being discarded. Unknown fields are not scanned to detect historical spellings. The strict Gateway client and server retain their separate codecs and validation.
