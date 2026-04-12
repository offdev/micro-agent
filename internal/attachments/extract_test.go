package attachments

import (
	"errors"
	"testing"
)

func TestExtractText_plain(t *testing.T) {
	got, err := ExtractText("note.txt", "text/plain", []byte("  hello  \n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestExtractText_tooLarge(t *testing.T) {
	_, err := ExtractText("big.txt", "text/plain", make([]byte, MaxDocumentBytes+1))
	if err != ErrTooLarge {
		t.Fatalf("err = %v", err)
	}
}

func TestExtractText_unsupportedBinary(t *testing.T) {
	_, err := ExtractText("x.bin", "application/octet-stream", []byte{0, 1, 2, 3, 4, 5, 6, 7, 0xff})
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat, got %v", err)
	}
}
