package codingagentkeys

import "time"

const (
	// maxKeys caps the live keys of one user: the tokens of the user's service
	// account that have neither expired nor been revoked. The cap is checked
	// before a key is created, so concurrent creations can exceed it briefly.
	maxKeys = 10
	// maxExpiryDays is the longest expiry a user may choose. No expiry stays
	// allowed.
	maxExpiryDays = 365

	day = 24 * time.Hour
)
