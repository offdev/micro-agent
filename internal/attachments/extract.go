// Package attachments extracts UTF-8 text from user-supplied documents (plain text, PDF).
package attachments

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// MaxDocumentBytes is the maximum raw file size accepted for extraction.
const MaxDocumentBytes = 10 << 20

var (
	// ErrTooLarge means the input exceeded MaxDocumentBytes.
	ErrTooLarge = errors.New("attachments: document too large")
	// ErrUnsupportedFormat means the type is not a supported text-bearing document.
	ErrUnsupportedFormat = errors.New("attachments: unsupported document format")
)

// ExtractText returns UTF-8 text suitable for feeding to an LLM.
// filename and mimeType are hints from the caller (e.g. Telegram metadata).
func ExtractText(filename, mimeType string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: empty file", ErrUnsupportedFormat)
	}
	if len(data) > MaxDocumentBytes {
		return "", ErrTooLarge
	}
	ext := strings.ToLower(filepath.Ext(filename))
	mt := strings.ToLower(strings.TrimSpace(mimeType))

	switch {
	case isPDFMagic(data) || ext == ".pdf" || mt == "application/pdf":
		return extractPDF(data)
	case isTextMIME(mt) || textExtension(ext):
		return sanitizeText(data), nil
	}

	// Last resort: treat as UTF-8 text if it looks like plain text (CLI/local paths).
	if mostlyPrintableUTF8(data) {
		return sanitizeText(data), nil
	}

	return "", ErrUnsupportedFormat
}

func isPDFMagic(b []byte) bool {
	return len(b) >= 5 && string(b[:5]) == "%PDF-"
}

func isTextMIME(mt string) bool {
	if mt == "" {
		return false
	}
	if strings.HasPrefix(mt, "text/") {
		return true
	}
	switch mt {
	case "application/json", "application/xml", "application/javascript",
		"application/x-yaml", "application/yaml", "application/x-sh":
		return true
	default:
		return false
	}
}

func textExtension(ext string) bool {
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".log",
		".json", ".xml", ".html", ".htm", ".yaml", ".yml",
		".go", ".rs", ".py", ".c", ".h", ".cc", ".cpp", ".hpp",
		".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".css",
		".sh", ".bash", ".zsh", ".toml", ".ini", ".cfg", ".conf",
		".sql", ".svg":
		return true
	default:
		return false
	}
}

func sanitizeText(data []byte) string {
	s := string(data)
	s = strings.ToValidUTF8(s, "\uFFFD")
	return strings.TrimSpace(s)
}

func mostlyPrintableUTF8(data []byte) bool {
	if !utf8.Valid(data) {
		// Still allow after sanitization path — caller uses sanitizeText.
		s := strings.ToValidUTF8(string(data), "")
		return mostlyPrintableString(s)
	}
	return mostlyPrintableString(string(data))
}

func mostlyPrintableString(s string) bool {
	if s == "" {
		return false
	}
	var good, total int
	for _, r := range s {
		total++
		switch {
		case r == '\n', r == '\r', r == '\t':
			good++
		case r >= 32 && r != 0x7f && r < 0x10000:
			good++
		}
	}
	return total > 0 && float64(good)/float64(total) >= 0.92
}

func extractPDF(data []byte) (string, error) {
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("attachments: pdf: %w", err)
	}
	var b strings.Builder
	n := r.NumPage()
	for i := 1; i <= n; i++ {
		page := r.Page(i)
		txt, err := page.GetPlainText(nil)
		if err != nil {
			return "", fmt.Errorf("attachments: pdf page %d: %w", i, err)
		}
		txt = strings.TrimSpace(txt)
		if txt != "" {
			b.WriteString(txt)
			b.WriteByte('\n')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", fmt.Errorf("%w: no extractable text in PDF", ErrUnsupportedFormat)
	}
	return out, nil
}
