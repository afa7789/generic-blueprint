package middleware

import (
	kitmw "github.com/afa/blueprint/kit/middleware"
)

// Request-id correlation is domain-free HTTP machinery: the implementation
// lives in github.com/afa/blueprint/kit/middleware. It is re-exported here so
// application call sites (cmd/server, handlers, testutil) keep a single
// middleware import and no policy is duplicated.
const HeaderRequestID = kitmw.HeaderRequestID

var (
	// RequestID installs the correlation middleware.
	RequestID = kitmw.RequestID
	// RequestIDFrom reads the correlation id of the current request.
	RequestIDFrom = kitmw.RequestIDFrom
)
