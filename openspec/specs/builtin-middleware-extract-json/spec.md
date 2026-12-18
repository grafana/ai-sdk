# builtin-middleware-extract-json Specification

## Purpose

Define how the opt-in `ExtractJSON` middleware removes fence tails from streamed text while preserving UTF-8 and independent text blocks.

## Requirements

### Requirement: Incrementally remove default JSON fence tails

Once prefix detection resolves, the default `ExtractJSON` stream SHALL emit confirmed content as valid UTF-8 for valid UTF-8 input. It SHALL retain only a possible closing fence and trailing whitespace, using the ECMAScript whitespace class to detect and remove the suffix.

#### Scenario: Split closing fence with a long whitespace tail

- **WHEN** an incrementally streamed text block ends with a closing triple-backtick fence followed by whitespace split across deltas
- **THEN** the closing fence and trailing whitespace SHALL NOT appear in emitted text
- **AND** separately serialized deltas SHALL reconstruct the content without replacement characters introduced by the transform

#### Scenario: A possible tail becomes part of the content

- **WHEN** further content disproves a possible trailing fence or whitespace
- **THEN** the middleware SHALL preserve the internal backticks and whitespace verbatim

#### Scenario: Prefix detection remains unresolved

- **WHEN** prefix detection is unresolved at text-end
- **THEN** the entire block SHALL use the same default transform as unary generation

### Requirement: Preserve independent text block transforms

`ExtractJSON` SHALL process each text ID independently. For a text block with a start and end, its emitted start SHALL precede its deltas and end. An optional custom transform SHALL receive the entire original text for that ID once at text-end, instead of using default fence handling.

#### Scenario: Interleaved custom-transformed blocks

- **WHEN** two text blocks receive interleaved deltas and use a custom transform
- **THEN** each emits its transformed text with its own ID only when its own block ends
