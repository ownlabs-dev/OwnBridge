//go:build !webui

package webui

import "io/fs"

// FS returns nil: this build does not include the web app (build web/
// into internal/webui/dist, then build with -tags webui).
func FS() fs.FS { return nil }
