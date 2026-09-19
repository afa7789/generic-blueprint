// Package pix is the Blueprint PIX kit: BRCode (EMV) payload generation with no
// dependency on the shell application.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/pix) released under
// the tag pix/vX.Y.Z. It never imports backend/internal/** — the boundary is
// enforced by backend/kit/check-boundary.sh, not by review.
//
// The payload primitive (brcode.go) lands here in task T-52, the drift-zero
// extraction pilot.
package pix
