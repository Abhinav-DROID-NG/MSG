package api

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Register calls POST /v1/register.
func (c *Client) Register(ctx context.Context, req proto.RegisterRequest) (proto.AuthResponse, error) {
	var out proto.AuthResponse
	body, err := proto.Marshal(req)
	if err != nil {
		return out, err
	}
	return out, c.do(ctx, "POST", "/v1/register", RequestTimeout, body, &out)
}

// Login calls POST /v1/login.
func (c *Client) Login(ctx context.Context, req proto.LoginRequest) (proto.AuthResponse, error) {
	var out proto.AuthResponse
	body, err := proto.Marshal(req)
	if err != nil {
		return out, err
	}
	return out, c.do(ctx, "POST", "/v1/login", RequestTimeout, body, &out)
}

// Logout calls POST /v1/logout.
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, "POST", "/v1/logout", RequestTimeout, nil, nil)
}

// User calls GET /v1/users/{username}.
func (c *Client) User(ctx context.Context, username string) (proto.PublicUser, error) {
	var out proto.PublicUser
	return out, c.do(ctx, "GET", "/v1/users/"+url.PathEscape(username), RequestTimeout, nil, &out)
}

// Contacts calls GET /v1/contacts.
func (c *Client) Contacts(ctx context.Context) ([]proto.PublicUser, error) {
	var out proto.ContactsResponse
	return out.Contacts, c.do(ctx, "GET", "/v1/contacts", RequestTimeout, nil, &out)
}

// AddContact calls PUT /v1/contacts/{username}.
func (c *Client) AddContact(ctx context.Context, username string) (proto.PublicUser, error) {
	var out proto.PublicUser
	return out, c.do(ctx, "PUT", "/v1/contacts/"+url.PathEscape(username), RequestTimeout, nil, &out)
}

// Send calls POST /v1/messages and returns "queued" or "duplicate".
func (c *Client) Send(ctx context.Context, env *proto.Envelope) (string, error) {
	body, err := env.Encode()
	if err != nil {
		return "", err
	}
	var out proto.SendResponse
	return out.Result, c.do(ctx, "POST", "/v1/messages", RequestTimeout, body, &out)
}

// Inbox calls GET /v1/inbox, long-polling up to wait.
func (c *Client) Inbox(ctx context.Context, wait time.Duration, limit int) ([]proto.InboxItem, error) {
	secs := int(wait / time.Second)
	path := fmt.Sprintf("/v1/inbox?wait=%d&limit=%d", secs, limit)
	var out proto.InboxResponse
	return out.Messages, c.do(ctx, "GET", path, LongPollTimeout, nil, &out)
}

// Ack calls POST /v1/inbox/ack.
func (c *Client) Ack(ctx context.Context, messageIDs []string) (int, error) {
	body, err := proto.Marshal(proto.AckRequest{MessageIDs: messageIDs})
	if err != nil {
		return 0, err
	}
	var out proto.AckResponse
	return out.Acked, c.do(ctx, "POST", "/v1/inbox/ack", RequestTimeout, body, &out)
}
