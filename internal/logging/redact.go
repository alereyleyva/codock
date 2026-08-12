package logging

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode"
)

const Redacted = "[REDACTED]"

var (
	authorizationPattern = regexp.MustCompile(`(?i)(\bauthorization\s*:\s*(?:basic|bearer)\s+)[^\s,;]+`)
	credentialPattern    = regexp.MustCompile(`(?i)(\b(?:[a-z0-9]+[_-])*(?:password|passwd|pwd|secret|token|api[_-]?key)\b\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
	credentialURLPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]+:)[^\s/@]+(@)`)
)

func Redact(message string) string {
	message = authorizationPattern.ReplaceAllString(message, `${1}`+Redacted)
	message = credentialURLPattern.ReplaceAllString(message, `${1}`+Redacted+`${2}`)
	return credentialPattern.ReplaceAllString(message, `${1}`+Redacted)
}

func redactAttr(attr slog.Attr) slog.Attr {
	if isSensitiveKey(attr.Key) {
		return slog.Attr{}
	}

	attr.Value = attr.Value.Resolve()
	switch attr.Value.Kind() {
	case slog.KindString:
		attr.Value = slog.StringValue(Redact(attr.Value.String()))
	case slog.KindAny:
		if err, ok := attr.Value.Any().(error); ok {
			attr.Value = slog.StringValue(Redact(err.Error()))
		} else if value, ok := attr.Value.Any().(fmt.Stringer); ok {
			attr.Value = slog.StringValue(Redact(value.String()))
		}
	case slog.KindGroup:
		attrs := attr.Value.Group()
		redacted := attrs[:0]
		for _, child := range attrs {
			if child = redactAttr(child); !child.Equal(slog.Attr{}) {
				redacted = append(redacted, child)
			}
		}
		attr.Value = slog.GroupValue(redacted...)
	}
	return attr
}

func isSensitiveKey(key string) bool {
	normalized := strings.Map(func(character rune) rune {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			return unicode.ToLower(character)
		}
		return -1
	}, key)
	for _, term := range []string{"authorization", "cookie", "credential", "passwd", "password", "pwd", "secret", "token", "apikey"} {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}
