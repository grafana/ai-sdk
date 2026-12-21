## Decision

The pinned @ai-sdk/anthropic 4.0.120 and @ai-sdk/amazon-bedrock 5.0.161 preserve the native matched string as normalized `stopSequence` metadata in unary and stream finish output. Use that value only for the `stop_sequence` reason and an exact match among the current caller's stop sequences. Never infer which sequence matched. No provider normalization changes.
