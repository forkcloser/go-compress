package gzipfile_test

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	kgzip "github.com/klauspost/compress/gzip"

	"github.com/forkcloser/go-compress/internal/gzipfile"
)

// TestNoErrorForGarbage: given no error for it, what follows the last
// member and begins no other ends the reading as the input's end does: the
// data read stands, and Read answers io.EOF.
func TestNoErrorForGarbage(t *testing.T) {
	t.Parallel()

	var member bytes.Buffer

	writer := kgzip.NewWriter(&member)
	if _, err := writer.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for name, after := range map[string]string{
		"bytes":             "junk",
		"zeros, then bytes": "\x00\x00junk",
		"half a magic":      "\x1fjunk",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			reader, err := gzipfile.NewReader(strings.NewReader(member.String()+after), nil)
			if err != nil {
				t.Fatal(err)
			}

			read := make(chan string, 1)

			go func() {
				data, err := io.ReadAll(reader)
				if err != nil {
					data = append(data, " and "+err.Error()...)
				}

				read <- string(data)
			}()

			select {
			case got := <-read:
				if got != "data" {
					t.Errorf("read %q, want the member's data and the end", got)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still reading after ten seconds")
			}
		})
	}
}
