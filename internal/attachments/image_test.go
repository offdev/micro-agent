package attachments

import "testing"

func TestImageMIME_magicPNG(t *testing.T) {
	pngHead := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0}
	got := ImageMIME("x.bin", "application/octet-stream", pngHead)
	if got != "image/png" {
		t.Fatalf("got %q", got)
	}
}

func TestImageMIME_declaredJPEG(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0}
	got := ImageMIME("x", "image/jpeg", jpeg)
	if got != "image/jpeg" {
		t.Fatalf("got %q", got)
	}
}

func TestImageMIME_svgRejected(t *testing.T) {
	if got := ImageMIME("x.svg", "image/svg+xml", []byte("<svg></svg>")); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestImageMIME_tooLarge(t *testing.T) {
	if got := ImageMIME("h.png", "image/png", make([]byte, MaxDocumentBytes+1)); got != "" {
		t.Fatalf("got %q", got)
	}
}
