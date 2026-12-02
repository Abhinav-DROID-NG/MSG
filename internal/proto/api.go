package proto

import "encoding/json"

// Bundle is a user's public key bundle. DHPubSig is the Ed25519 signature
// over "msg-dhkey-v1" || DHPub.
type Bundle struct {
	SignPub  []byte `json:"sign_pub"`
	DHPub    []byte `json:"dh_pub"`
	DHPubSig []byte `json:"dh_pub_sig"`
}

// RegisterRequest is the body of POST /v1/register.
type RegisterRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Bundle   Bundle `json:"bundle"`
}

// LoginRequest is the body of POST /v1/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// User identifies an account.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// AuthResponse is returned by register and login.
type AuthResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	User      User   `json:"user"`
}

// PublicUser is a user with their public key bundle.
type PublicUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Bundle   Bundle `json:"bundle"`
}

// ContactsResponse is returned by GET /v1/contacts.
type ContactsResponse struct {
	Contacts []PublicUser `json:"contacts"`
}

// Send results.
const (
	ResultQueued    = "queued"
	ResultDuplicate = "duplicate"
)

// SendResponse is returned by POST /v1/messages.
type SendResponse struct {
	Result string `json:"result"`
}

// InboxItem is one pending envelope. FromUsername lets the client fetch the
// sender's bundle; the client checks it against Envelope.From.
type InboxItem struct {
	Seq          int64           `json:"seq"`
	FromUsername string          `json:"from_username"`
	Envelope     json.RawMessage `json:"envelope"`
}

// InboxResponse is returned by GET /v1/inbox.
type InboxResponse struct {
	Messages []InboxItem `json:"messages"`
}

// AckRequest is the body of POST /v1/inbox/ack.
type AckRequest struct {
	MessageIDs []string `json:"message_ids"`
}

// AckResponse reports how many queued envelopes were deleted.
type AckResponse struct {
	Acked int `json:"acked"`
}

// ErrorBody is the inner part of an error response.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse is the body of every non-2xx response.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// HealthResponse is returned by GET /healthz.
type HealthResponse struct {
	Status string `json:"status"`
}
