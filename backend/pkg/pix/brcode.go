package pix

import kitpix "github.com/afa/blueprint/kit/pix"

// GeneratePayload generates a PIX BRCode EMV payload. It delegates to the PIX
// kit primitive (github.com/afa/blueprint/kit/pix); this wrapper keeps the
// shell's existing callers compiling against the unchanged API.
//
// ponytail: pass-through shim; delete it and this file once internal/handlers
// imports the kit directly.
func GeneratePayload(key, beneficiary, city string, amountCents int64) string {
	return kitpix.GeneratePayload(key, beneficiary, city, amountCents)
}
