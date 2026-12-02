// Package term provides the two terminal operations the CLI needs, using
// only the standard library: detecting a terminal and reading a password
// without echo (via ioctl on Linux and macOS).
//
// It must not import any other MSG package.
package term
