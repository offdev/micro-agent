package attachments

import (
	"path/filepath"
	"strings"
)

// ImageMIME returns a concrete image/* MIME type when data looks like a supported
// raster image (JPEG, PNG, GIF, WebP). filename and mimeType are hints; magic
// bytes win when the hints are ambiguous. SVG is excluded (text/XML, not passed as vision).
func ImageMIME(filename, mimeType string, data []byte) string {
	if len(data) == 0 {
		return ""
	}
	if len(data) > MaxDocumentBytes {
		return ""
	}
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if mt == "image/svg+xml" {
		return ""
	}
	if strings.HasPrefix(mt, "image/") {
		return normalizeRasterMIME(mt, data)
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg":
		if isJPEG(data) {
			return "image/jpeg"
		}
	case ".png":
		if isPNG(data) {
			return "image/png"
		}
	case ".gif":
		if isGIF(data) {
			return "image/gif"
		}
	case ".webp":
		if isWebP(data) {
			return "image/webp"
		}
	}
	switch {
	case isJPEG(data):
		return "image/jpeg"
	case isPNG(data):
		return "image/png"
	case isGIF(data):
		return "image/gif"
	case isWebP(data):
		return "image/webp"
	default:
		return ""
	}
}

func normalizeRasterMIME(mt string, data []byte) string {
	switch mt {
	case "image/jpg":
		return "image/jpeg"
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return mt
	case "image/pjpeg":
		if isJPEG(data) {
			return "image/jpeg"
		}
		return ""
	default:
		// Unknown image/* — verify magic so we do not send garbage as vision input.
		switch {
		case strings.Contains(mt, "jpeg") || strings.Contains(mt, "jpg"):
			if isJPEG(data) {
				return "image/jpeg"
			}
		case strings.Contains(mt, "png"):
			if isPNG(data) {
				return "image/png"
			}
		case strings.Contains(mt, "gif"):
			if isGIF(data) {
				return "image/gif"
			}
		case strings.Contains(mt, "webp"):
			if isWebP(data) {
				return "image/webp"
			}
		default:
			return ImageMIME("", "", data)
		}
		return ""
	}
}

func isJPEG(b []byte) bool {
	return len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff
}

func isPNG(b []byte) bool {
	return len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n"
}

func isGIF(b []byte) bool {
	return len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a")
}

func isWebP(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}
