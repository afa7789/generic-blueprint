package middleware

import (
	"net/url"
	"strings"

	kitmw "github.com/afa/blueprint/kit/middleware"
)

// The per-route body-ceiling mechanism (the fasthttp HeaderReceived hook) is
// domain-free and lives in github.com/afa/blueprint/kit/middleware. What stays
// here is the policy: which route legitimately carries a large payload and how
// large the app lets it be.

// UploadBodyLimitBytes caps the multipart upload route. It is still clamped by
// the global ceiling, so nothing accepts more than MAX_REQUEST_BODY_MB.
const UploadBodyLimitBytes = 32 << 20 // 32 MiB

// JSONBodyLimitBytes is the ceiling every route that is not listed in a rule
// gets; re-exported from the kit.
const JSONBodyLimitBytes = kitmw.JSONBodyLimitBytes

// UploadPath is the multipart upload endpoint (covers, banners, brand kit).
const UploadPath = "/api/v1/admin/upload"

// RouteBodyLimit gives one path its own body ceiling. It is the kit type so a
// rule built here can be handed straight to the kit installer.
type RouteBodyLimit = kitmw.RouteBodyLimit

// InstallRouteBodyLimits enables route-aware body ceilings on app; re-exported
// from the kit.
var InstallRouteBodyLimits = kitmw.InstallRouteBodyLimits

// DefaultBodyLimits are the routes that legitimately carry a large payload: the
// multipart admin upload, and the presigned direct PUTs the browser makes
// against the local storage prefix (storagePrefix, i.e. STORAGE_URL_PREFIX).
// Everything else is capped at JSONBodyLimitBytes.
//
// storagePrefix is the mount point config hands the storage backend; it may be
// a path ("/static") or an absolute URL ("http://host/static"). Its path
// component is what the request carries, so that is what the rule uses.
func DefaultBodyLimits(storagePrefix string) []RouteBodyLimit {
	rules := []RouteBodyLimit{{Path: UploadPath, MaxBytes: UploadBodyLimitBytes}}
	if prefix := pathPrefix(storagePrefix); prefix != "" {
		rules = append(rules, RouteBodyLimit{Path: prefix, MaxBytes: UploadBodyLimitBytes})
	}
	return rules
}

// pathPrefix turns a storage mount point into a trailing-slash path rule. An
// unparseable or path-less prefix yields "", which matches nothing.
func pathPrefix(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Path == "" || u.Path == "/" {
		return ""
	}
	return strings.TrimRight(u.Path, "/") + "/"
}
