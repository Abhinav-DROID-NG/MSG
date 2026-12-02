package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

func TestParseServerURL(t *testing.T) {
	ok := map[string]bool{
		"https://msg.example.com":   false,
		"https://msg.example.com/":  false,
		"http://127.0.0.1:8080":     false,
		"http://localhost:8080":     false,
		"http://[::1]:8080":         false,
		"http://msg.example.com":    true, // only with insecure
		"https://h.example/prefix/": false,
	}
	for raw, needsInsecure := range ok {
		_, err := ParseServerURL(raw, false)
		if needsInsecure != (err != nil) {
			t.Errorf("ParseServerURL(%q, false) = %v", raw, err)
		}
		if _, err := ParseServerURL(raw, true); err != nil {
			t.Errorf("ParseServerURL(%q, true) = %v", raw, err)
		}
	}
	if _, err := ParseServerURL("http://msg.example.com", false); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("plain http: %v", err)
	}
	for _, raw := range []string{"", "ftp://x", "https://", "https://u:p@h", "https://h?x=1", "https://h#f", "::"} {
		if _, err := ParseServerURL(raw, true); !errors.Is(err, proto.ErrInvalid) {
			t.Errorf("ParseServerURL(%q) = %v", raw, err)
		}
	}
	if u, _ := ParseServerURL(" https://h.example/ ", false); u.String() != "https://h.example" {
		t.Errorf("normalized = %s", u)
	}
}

type recorded struct {
	method, path, auth, body string
}

func fakeRelay(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*Client, *[]recorded) {
	t.Helper()
	var calls []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, recorded{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), string(b)})
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{ServerURL: srv.URL, Token: "mst_tok", Transport: NewTransport()})
	if err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestEndpoints(t *testing.T) {
	ctx := context.Background()
	user := proto.PublicUser{ID: strings.Repeat("a", 32), Username: "bob"}
	c, calls := fakeRelay(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/register", "/v1/login":
			writeJSON(w, 200, proto.AuthResponse{Token: "mst_new", User: proto.User{ID: user.ID, Username: "alice"}})
		case "/v1/logout":
			w.WriteHeader(204)
		case "/v1/users/bob", "/v1/contacts/bob":
			writeJSON(w, 200, user)
		case "/v1/contacts":
			writeJSON(w, 200, proto.ContactsResponse{Contacts: []proto.PublicUser{user}})
		case "/v1/messages":
			writeJSON(w, 202, proto.SendResponse{Result: proto.ResultQueued})
		case "/v1/inbox":
			writeJSON(w, 200, proto.InboxResponse{Messages: []proto.InboxItem{{Seq: 1, FromUsername: "bob", Envelope: json.RawMessage(`{}`)}}})
		case "/v1/inbox/ack":
			writeJSON(w, 200, proto.AckResponse{Acked: 2})
		}
	})
	if r, err := c.Register(ctx, proto.RegisterRequest{Username: "alice"}); err != nil || r.Token != "mst_new" {
		t.Fatalf("Register = %+v %v", r, err)
	}
	if r, err := c.Login(ctx, proto.LoginRequest{Username: "alice"}); err != nil || r.User.Username != "alice" {
		t.Fatalf("Login = %+v %v", r, err)
	}
	if u, err := c.User(ctx, "bob"); err != nil || u.ID != user.ID {
		t.Fatalf("User = %+v %v", u, err)
	}
	if u, err := c.AddContact(ctx, "bob"); err != nil || u.Username != "bob" {
		t.Fatalf("AddContact = %+v %v", u, err)
	}
	if l, err := c.Contacts(ctx); err != nil || len(l) != 1 {
		t.Fatalf("Contacts = %+v %v", l, err)
	}
	env := &proto.Envelope{V: 1}
	if r, err := c.Send(ctx, env); err != nil || r != proto.ResultQueued {
		t.Fatalf("Send = %q %v", r, err)
	}
	if items, err := c.Inbox(ctx, 25*time.Second, 100); err != nil || len(items) != 1 {
		t.Fatalf("Inbox = %+v %v", items, err)
	}
	if n, err := c.Ack(ctx, []string{"m1", "m2"}); err != nil || n != 2 {
		t.Fatalf("Ack = %d %v", n, err)
	}
	if err := c.Logout(ctx); err != nil {
		t.Fatalf("Logout = %v", err)
	}
	want := []recorded{
		{"POST", "/v1/register", "Bearer mst_tok", `{"username":"alice","password":"","bundle":{"sign_pub":null,"dh_pub":null,"dh_pub_sig":null}}`},
		{"POST", "/v1/login", "Bearer mst_tok", `{"username":"alice","password":""}`},
		{"GET", "/v1/users/bob", "Bearer mst_tok", ""},
		{"PUT", "/v1/contacts/bob", "Bearer mst_tok", ""},
		{"GET", "/v1/contacts", "Bearer mst_tok", ""},
		{"POST", "/v1/messages", "Bearer mst_tok", ""},
		{"GET", "/v1/inbox?wait=25&limit=100", "Bearer mst_tok", ""},
		{"POST", "/v1/inbox/ack", "Bearer mst_tok", `{"message_ids":["m1","m2"]}`},
		{"POST", "/v1/logout", "Bearer mst_tok", ""},
	}
	for i, w := range want {
		got := (*calls)[i]
		if got.method != w.method || got.path != w.path || got.auth != w.auth || (w.body != "" && got.body != w.body) {
			t.Errorf("call %d = %+v, want %+v", i, got, w)
		}
	}
	if c.ServerURL() == "" || c.WithToken("").token != "" || c.token != "mst_tok" {
		t.Error("WithToken modified the original client")
	}
}

func TestErrorMapping(t *testing.T) {
	ctx := context.Background()
	status := 403
	body := `{"error":{"code":"forbidden","message":"recipient is not in your contacts"}}`
	c, _ := fakeRelay(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	_, err := c.User(ctx, "bob")
	var apiErr *Error
	if !errors.Is(err, proto.ErrForbidden) || !errors.As(err, &apiErr) || apiErr.Status != 403 || err.Error() != "recipient is not in your contacts" {
		t.Fatalf("err = %v", err)
	}
	status, body = 404, "404 page not found"
	if _, err := c.User(ctx, "bob"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("plain 404: %v", err)
	}
	status, body = 502, "bad gateway"
	if _, err := c.User(ctx, "bob"); !errors.Is(err, proto.ErrInternal) || !strings.Contains(err.Error(), "502") {
		t.Fatalf("plain 502: %v", err)
	}
	status, body = 200, "not json"
	if _, err := c.User(ctx, "bob"); !errors.Is(err, proto.ErrInternal) {
		t.Fatalf("malformed body: %v", err)
	}
}

func TestUnreachableAndCancel(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	c, err := New(Options{ServerURL: "http://" + addr})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Contacts(context.Background()); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("closed port: %v", err)
	}
	block := make(chan struct{})
	slow, _ := fakeRelay(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	})
	defer close(block)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if _, err := slow.Inbox(ctx, time.Second, 1); !errors.Is(err, context.Canceled) || errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := New(Options{ServerURL: "http://example.com"}); !errors.Is(err, ErrInsecureURL) {
		t.Fatalf("insecure: %v", err)
	}
}

func TestSendEncodeError(t *testing.T) {
	c, _ := New(Options{ServerURL: "http://127.0.0.1:1"})
	if _, err := c.Send(context.Background(), nil); err == nil {
		t.Fatal("Send(nil) succeeded")
	}
}
