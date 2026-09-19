// Package metrics is the Blueprint observability kit: the declared metric
// catalog, the collector that materializes derived gauges, and the in-process
// health checker with a cached report.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/metrics) released
// under the tag metrics/vX.Y.Z and consumed by the shell through the workspace.
// It never imports backend/internal/** — the boundary is enforced by
// backend/kit/check-boundary.sh, not by review.
//
// Nothing here is package-level state: every primitive is built from an
// explicit configuration struct its caller owns, so two collectors or two
// checkers can live in one process without sharing values.
package metrics
