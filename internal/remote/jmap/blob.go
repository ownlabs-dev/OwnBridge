package jmap

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// templateVar matches a variable of a URL template (RFC 6570 level 1).
var templateVar = regexp.MustCompile(`\{[A-Za-z]+\}`)

// expand fills a URL template; every value is percent-encoded except
// unreserved characters (simple string expansion). Unknown variables
// become empty.
func expand(tmpl string, vars map[string]string) string {
	return templateVar.ReplaceAllStringFunc(tmpl, func(v string) string {
		return escapeAll(vars[v[1:len(v)-1]])
	})
}

func escapeAll(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		const hex = "0123456789ABCDEF"
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// sessionURL parses a filled URL of the session and checks it is still
// on the session's origin.
func sessionURL(s *Session, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !sameOrigin(u, s.url) {
		return nil, otherOrigin()
	}
	return u, nil
}

// Blob is an uploaded blob (RFC 8620 6.1).
type Blob struct {
	AccountID string `json:"accountId"`
	BlobID    string `json:"blobId"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
}

// Upload stores data as a blob of the account. data is at most the
// smaller of MaxUploadBytes and the server's maxSizeUpload.
func (c *Client) Upload(ctx context.Context, accountID, contentType string, data []byte) (*Blob, error) {
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, err
	}
	if s.UploadURL == "" {
		return nil, remote.Fail(remote.CodeProtocol, "the server offers no uploads")
	}
	limit := MaxUploadBytes
	if s.Core.MaxSizeUpload > 0 {
		limit = min(limit, s.Core.MaxSizeUpload)
	}
	if int64(len(data)) > limit {
		return nil, &RequestError{Type: ErrLimit, Limit: "maxSizeUpload", Detail: "the file is larger than the server takes"}
	}
	if _, _, err := mime.ParseMediaType(contentType); err != nil || strings.ContainsAny(contentType, "\r\n") {
		contentType = "application/octet-stream"
	}
	u, err := sessionURL(s, expand(s.UploadURL, map[string]string{"accountId": accountID}))
	if err != nil {
		return nil, err
	}
	resp, err := c.send(ctx, http.MethodPost, u, contentType, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, c.httpError(resp)
	}
	defer resp.Body.Close()
	var b Blob
	if err := readJSON(resp.Body, 64<<10, &b); err != nil {
		return nil, c.fail(err)
	}
	if b.BlobID == "" {
		return nil, remote.Fail(remote.CodeProtocol, "the server did not say which file it stored")
	}
	return &b, nil
}

// Download reads a blob of at most max bytes (and at most
// MaxResponseBytes); a larger one fails with code too_large. name and
// contentType go into the download URL.
func (c *Client) Download(ctx context.Context, accountID, blobID, name, contentType string, max int64) ([]byte, error) {
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, err
	}
	if s.DownloadURL == "" {
		return nil, remote.Fail(remote.CodeProtocol, "the server offers no downloads")
	}
	if max <= 0 || max > MaxResponseBytes {
		max = MaxResponseBytes
	}
	if name == "" {
		name = "blob"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	u, err := sessionURL(s, expand(s.DownloadURL, map[string]string{
		"accountId": accountID, "blobId": blobID, "name": name, "type": contentType,
	}))
	if err != nil {
		return nil, err
	}
	resp, err := c.send(ctx, http.MethodGet, u, "", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.httpError(resp)
	}
	defer resp.Body.Close()
	if resp.ContentLength > max {
		return nil, remote.Fail(remote.CodeTooLarge, netguard.ErrTooMuch.Error())
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, c.fail(err)
	}
	if int64(len(data)) > max {
		return nil, remote.Fail(remote.CodeTooLarge, netguard.ErrTooMuch.Error())
	}
	return data, nil
}
