package auth

import (
	"net/url"
	"strings"
)

const maxRedirectDecodePasses = 3

func sanitizeRedirect(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return "/"
	}

	decoded := raw
	for range maxRedirectDecodePasses {
		unescaped, err := url.PathUnescape(decoded)
		if err != nil || unescaped == decoded {
			break
		}

		decoded = unescaped
	}

	if !strings.HasPrefix(decoded, "/") || strings.HasPrefix(decoded, "//") ||
		strings.ContainsAny(decoded, "\\\r\n\x00") {
		return "/"
	}

	return raw
}
