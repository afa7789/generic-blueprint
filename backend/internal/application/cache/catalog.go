package cache

// Definition is the versioned definition of one cacheable stage: the version
// its cache key is built from, and the text it is defined by — the prompt an
// LLM stage sends, the template a render stage fills — or "" for a stage
// defined by code alone.
//
// Version and text move together. Bumping the version is what invalidates the
// stage's cached outputs; the gate test pins the hash of each version's text,
// so editing the text without bumping the version fails the build instead of
// leaving a cache key that no longer describes what the stage runs.
type Definition struct {
	Version string
	Text    string
}

// Catalog pins every stage name to its versioned definition. A pipeline refuses
// to run a stage the catalog does not govern, so no stage can execute — and
// cache its output — under an unversioned definition.
type Catalog map[string]Definition
