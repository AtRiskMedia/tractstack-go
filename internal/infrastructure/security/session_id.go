package security

// ValidSessionID reports whether s may be used as a visitor session id: 1 to 64
// characters from A-Z, a-z, 0-9, '_' and '-'. That accepts ULIDs and the browser's
// "client-<ms>-<base36>" ids, and keeps quotes, newlines and slashes out of the cache
// keys and the SSE stream.
func ValidSessionID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
