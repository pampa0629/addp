// Package catalogfeed implements the opaque wire format shared by Catalog sources.
package catalogfeed

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// Encode preserves the original encoding of both change identities and positions.
// The identity comes from the row ID, the cursor from the transactional sequence.
func Encode(n int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(n, 10)))
}

func Decode(cursor string) (int64, error) {
	cursor = strings.TrimSpace(cursor)
	if cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != string(raw) {
		return 0, fmt.Errorf("invalid catalog cursor")
	}
	return n, nil
}

func Version(sequence int64) string { return fmt.Sprintf("%020d", sequence) }
