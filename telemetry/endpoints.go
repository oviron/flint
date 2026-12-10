// Package telemetry holds endpoints.json, where Flint's crash reports and
// statistics go, and builds it into the app. The running copies also read
// the same file from the main branch on GitHub, so the endpoints can move or
// be turned off (enabled: false) without a release; see internal/telemetry.
package telemetry

import _ "embed"

// Endpoints is endpoints.json as it was when the app was built.
//
//go:embed endpoints.json
var Endpoints []byte
