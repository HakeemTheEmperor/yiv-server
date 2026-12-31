package models

import "time"

// GitHubConnection is a user's stored GitHub link, enabling v1.5 contribution
// sync (decisions/0017, 0018). One per user (keyed by UserID). TokenEnc is the
// AES-256-GCM-sealed OAuth token (nonce-prefixed); it is decrypted in-process
// only at sync time and never leaves the server. LastSyncedAt / LastError track
// the most recent sync outcome; a non-nil LastError surfaces as needs-reconnect.
type GitHubConnection struct {
	UserID       string
	TokenEnc     []byte
	Scopes       string
	GitHubLogin  string
	LastSyncedAt *time.Time
	LastError    *string
	ConnectedAt  time.Time
}
