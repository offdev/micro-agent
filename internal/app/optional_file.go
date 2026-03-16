package app

import (
	"os"
	"strings"
)

// readOptionalFile reads path and returns trimmed content, or defaultContent on any error.
func readOptionalFile(path string, defaultContent string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultContent
	}
	return strings.TrimSpace(string(data))
}
