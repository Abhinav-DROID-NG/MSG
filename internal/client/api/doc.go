// Package api is the client's typed HTTP client for the relay's /v1 API:
// one method per endpoint. It maps error responses back to proto's sentinel
// errors and network failures to proto.ErrUnreachable.
//
// It must not import anything under internal/server or any client feature
// package.
package api
