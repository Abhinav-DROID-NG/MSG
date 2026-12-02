package proto

import "time"

// Protocol and size limits.
const (
	// Version is the envelope and protocol version ("v" field).
	Version = 1
	// MaxTextBytes is the largest text message, in bytes of UTF-8.
	MaxTextBytes = 8 * 1024
	// MaxPayloadBytes is the largest encoded payload before padding.
	MaxPayloadBytes = 40 * 1024
	// MaxEnvelopeBytes is the largest envelope JSON the relay accepts.
	MaxEnvelopeBytes = 64 * 1024
	// MaxRequestBytes bounds every other JSON request body.
	MaxRequestBytes = 16 * 1024
	// MaxInboxLimit is the most envelopes returned by one inbox request.
	MaxInboxLimit = 100
	// MaxWaitSeconds is the longest inbox long-poll.
	MaxWaitSeconds = 30
	// MaxAckIDs is the most message IDs in one acknowledgement.
	MaxAckIDs = MaxInboxLimit
	// MessageRetention is how long undelivered messages are kept.
	MessageRetention = 30 * 24 * time.Hour
	// TokenPrefix starts every session token.
	TokenPrefix = "mst_"
)
