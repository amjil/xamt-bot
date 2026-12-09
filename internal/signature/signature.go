package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidTimestamp    = errors.New("invalid_timestamp")
	ErrTimestampOutOfRange = errors.New("timestamp_out_of_range")
	ErrInvalidSignature    = errors.New("invalid_signature")
)

// Sign computes "sha256=" + lowercase hex HMAC-SHA256(secret, timestamp + "." + rawBody).
func Sign(rawBody []byte, timestamp, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(rawBody)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify validates the timestamp window and performs a constant-time HMAC check.
func Verify(rawBody []byte, timestamp, providedSig, secret string, now time.Time, tolerance time.Duration) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrInvalidTimestamp
	}

	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > int64(tolerance.Seconds()) {
		return ErrTimestampOutOfRange
	}

	expected := Sign(rawBody, timestamp, secret)
	normalized := normalizeSignature(providedSig)

	if !SecureCompare(expected, normalized) {
		return ErrInvalidSignature
	}
	return nil
}

func SecureCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func normalizeSignature(sig string) string {
	if rest, ok := strings.CutPrefix(sig, "sha256="); ok {
		return "sha256=" + strings.ToLower(rest)
	}
	return strings.ToLower(sig)
}
