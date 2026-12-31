package catalog

import (
	"fmt"
	"strings"
)

// NormalizeMBID accepts a canonical hyphenated UUID or a compact 32-hex
// MusicBrainz ID and returns its lower-case canonical UUID representation.
func NormalizeMBID(value string) (string, error) {
	value = strings.TrimSpace(value)
	compact := value
	if strings.Contains(value, "-") {
		if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
			return "", fmt.Errorf("invalid MusicBrainz ID %q: malformed UUID separators", value)
		}
		compact = strings.ReplaceAll(value, "-", "")
	}
	if len(compact) != 32 {
		return "", fmt.Errorf("invalid MusicBrainz ID %q: expected 32 hexadecimal characters", value)
	}
	for _, r := range compact {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return "", fmt.Errorf("invalid MusicBrainz ID %q: non-hexadecimal character", value)
		}
	}
	compact = strings.ToLower(compact)
	return compact[0:8] + "-" + compact[8:12] + "-" + compact[12:16] + "-" + compact[16:20] + "-" + compact[20:32], nil
}
