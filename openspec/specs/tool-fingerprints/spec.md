# tool-fingerprints Specification

## Purpose

Define stable hashes of tool definitions so applications can detect drift against a trusted baseline without discarding schema precision.

## Requirements

### Requirement: Tool fingerprints preserve schema meaning

FingerprintTools SHALL hash each tool's static description tag, resolved input schema and title as UTF-8 using SHA-256 and unpadded URL-safe Base64. It SHALL encode an empty Go title as `undefined` and a nonempty title as a JSON string. It SHALL use ECMAScript primitive encoding and UTF-16 object key order for representable JSON values, and SHALL report an error if that encoding would change a schema number's exact decimal value.

#### Scenario: Equivalent schema numbers have the same fingerprint

- **WHEN** equivalent definitions use schema numbers written as `1`, `1.0` or `1e0`
- **THEN** their fingerprints SHALL be identical

#### Scenario: Number precision would be lost

- **WHEN** a schema contains a number whose finite ECMAScript output would have a different decimal value, or cannot be represented as a finite ECMAScript number
- **THEN** fingerprinting SHALL return an error

#### Scenario: The definition contains invalid Unicode

- **WHEN** the definition would require replacing an invalid UTF-8 sequence or an unpaired surrogate in the schema
- **THEN** fingerprinting SHALL return an error rather than hashing the replacement character

#### Scenario: An earlier fingerprint differs after upgrade

- **WHEN** an application compares a new digest with a stored digest and the canonical bytes have changed
- **THEN** drift detection SHALL still report the mismatch
- **AND** the SDK SHALL NOT automatically replace or trust the stored baseline
