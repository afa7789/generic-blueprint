package cache

import "testing"

// Hash must not collide across a different split of the same bytes, which is
// what the length prefix buys: without it "ab"+"c" and "a"+"bc" would hash the
// same payload.
func TestHashSeparatesPartBoundaries(t *testing.T) {
	if Hash("ab", "c") == Hash("a", "bc") {
		t.Fatal("(ab, c) and (a, bc) hashed to the same key")
	}
	if Hash("a") == Hash("a", "") {
		t.Fatal(`("a") and ("a", "") hashed to the same key`)
	}
}

// The version is the component that invalidates a stage: the same input under a
// bumped version must produce a different cache key.
func TestFingerprintDependsOnVersion(t *testing.T) {
	key := Fingerprint("1", "draft", "brief")
	if key != Fingerprint("1", "draft", "brief") {
		t.Fatal("the same version and input produced two different keys")
	}
	if key == Fingerprint("2", "draft", "brief") {
		t.Fatal("a bumped version kept the same key; the stage would serve a stale output")
	}
	if key == Fingerprint("1", "render", "brief") {
		t.Fatal("two stages shared a key")
	}
	if key == Fingerprint("1", "draft", "other") {
		t.Fatal("two inputs shared a key")
	}
}
