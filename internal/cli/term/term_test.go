package term

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadLine(t *testing.T) {
	cases := map[string]string{"secret\nrest": "secret", "win\r\n": "win", "noeol": "noeol"}
	for in, want := range cases {
		r := strings.NewReader(in)
		got, err := ReadLine(r)
		if err != nil || got != want {
			t.Errorf("ReadLine(%q) = %q, %v", in, got, err)
		}
		if in == "secret\nrest" {
			rest, _ := io.ReadAll(r)
			if string(rest) != "rest" {
				t.Errorf("ReadLine consumed past the newline: %q", rest)
			}
		}
	}
	if _, err := ReadLine(strings.NewReader("")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("empty input: %v", err)
	}
	if _, err := ReadLine(strings.NewReader(strings.Repeat("x", 2000))); err == nil {
		t.Error("over-long line accepted")
	}
	if _, err := ReadLine(iotest.ErrReader(errors.New("boom"))); err == nil {
		t.Error("read error ignored")
	}
}

func TestNotTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "notatty")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f.Fd()) {
		t.Fatal("regular file reported as a terminal")
	}
	if _, err := ReadPassword(f); !errors.Is(err, ErrNotTerminal) {
		t.Fatalf("ReadPassword on a file: %v", err)
	}
	if _, err := disableEcho(f.Fd()); err == nil {
		t.Fatal("disableEcho on a file succeeded")
	}
}
