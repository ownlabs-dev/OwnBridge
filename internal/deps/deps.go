// Package deps pins the module's dependencies while the packages using
// them are being written in parallel. Remove it once every dependency is
// imported for real (then run go mod tidy).
package deps

import (
	_ "github.com/emersion/go-ical"
	_ "github.com/emersion/go-imap/v2"
	_ "github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-imap/v2/imapserver"
	_ "github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	_ "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	_ "github.com/emersion/go-sasl"
	_ "github.com/emersion/go-smtp"
	_ "github.com/emersion/go-vcard"
	_ "github.com/emersion/go-webdav"
	_ "github.com/emersion/go-webdav/caldav"
	_ "github.com/emersion/go-webdav/carddav"
	_ "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "github.com/ownlabs-dev/ablage"
	_ "github.com/ownlabs-dev/panzerschrank"
	_ "github.com/ownlabs-dev/sesam/v2"
	_ "github.com/ownlabs-dev/sesam/v2/plugins/oauthserver"
	_ "github.com/teambition/rrule-go"
	_ "golang.org/x/net/html"
	_ "golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"
)
