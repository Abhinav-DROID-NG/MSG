package term

import (
	"errors"
	"io"
	"os"
	"strings"
)

// ErrNotTerminal is returned by ReadPassword when f is not a terminal.
var ErrNotTerminal = errors.New("term: not a terminal")

// maxLine bounds a password line.
const maxLine = 1024

// ReadPassword reads one line from the terminal f with echo disabled. The
// trailing newline is not included.
func ReadPassword(f *os.File) (string, error) {
	fd := f.Fd()
	if !IsTerminal(fd) {
		return "", ErrNotTerminal
	}
	restore, err := disableEcho(fd)
	if err != nil {
		return "", err
	}
	defer restore()
	return ReadLine(f)
}

// ReadLine reads bytes up to a newline (or EOF) one at a time, so nothing
// after the line is consumed. It strips a trailing "\r".
func ReadLine(r io.Reader) (string, error) {
	var sb strings.Builder
	var b [1]byte
	for sb.Len() <= maxLine {
		n, err := r.Read(b[:])
		if n == 1 {
			if b[0] == '\n' {
				return strings.TrimSuffix(sb.String(), "\r"), nil
			}
			sb.WriteByte(b[0])
		}
		if errors.Is(err, io.EOF) {
			if sb.Len() == 0 {
				return "", io.ErrUnexpectedEOF
			}
			return strings.TrimSuffix(sb.String(), "\r"), nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("term: line too long")
}
