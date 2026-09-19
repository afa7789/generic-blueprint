// Package cache holds the versioned fingerprint primitives that make pipeline
// stages cacheable: a stage outcome is addressed by the fingerprint of its
// definition version and of its input, so bumping a version invalidates that
// stage's cached output and leaves every other stage alone.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// Hash returns the hex SHA-256 of the parts. Every part is written with its
// length in front of it, so two different part lists never share a digest:
// ("ab", "c") and ("a", "bc") are distinct keys.
func Hash(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(strconv.Itoa(len(part))))
		h.Write([]byte{':'})
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Fingerprint returns the cache key of one stage outcome: the version of the
// stage's definition, followed by everything the outcome depends on — the stage
// name and its input. Changing the version moves the key even when the input is
// identical, which is how a version bump invalidates only the stages pinned to
// it.
func Fingerprint(version string, parts ...string) string {
	return Hash(append([]string{version}, parts...)...)
}
