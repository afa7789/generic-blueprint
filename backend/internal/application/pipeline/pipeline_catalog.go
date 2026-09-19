package pipeline

import "github.com/afa/blueprint/backend/internal/application/cache"

// The canonical stages of the content pipeline: a deterministic normalize pass,
// an LLM draft, and a render. A consumer supplies the Run for each of them and
// resolves its prompt and layout text from StageCatalog.
const (
	StageNormalize = "normalize"
	StageDraft     = "draft"
	StageRender    = "render"
)

// StageCatalog is the shipped version catalog and the one place a stage
// definition — its version and the text it runs — is declared.
//
// The version is the version component of the stage's cache key, so bumping it
// invalidates that stage's cached outputs and leaves every other stage alone.
// The gate test (pipeline_gate_test.go) pins each version's text hash: editing
// a prompt or layout without bumping its version fails the build rather than
// leaving a cache key that no longer describes what the stage runs. Add a
// definition here when a consumer adds a stage.
var StageCatalog = cache.Catalog{
	StageNormalize: {Version: "1", Text: ""},
	StageDraft: {
		Version: "1",
		Text: "Write a draft from the normalized brief. Return JSON with title, " +
			"slug, excerpt, and content.",
	},
	StageRender: {
		Version: "1",
		Text:    "<article><h1>{{.Title}}</h1>{{.Content}}</article>",
	},
}
