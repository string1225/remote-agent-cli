package codexsetup

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const maxHTTPResponsePreview = 2048

// HTTPResponseDetails omits headers and URL parameters. Render values as text.
type HTTPResponseDetails struct {
	StatusCode int    `json:"statusCode"`
	URL        string `json:"url"`
	Body       string `json:"body,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type HTTPResponseError struct {
	Details HTTPResponseDetails
	action  string
}

func (e *HTTPResponseError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d", e.action, e.Details.StatusCode)
}

var credentialInResponse = regexp.MustCompile(`(?i)\b(?:[a-z0-9_-]+[-_])?(?:authorization|cookie|token|secret|password|credential|api[-_ ]?key|signature|session[-_ ]?id)["']?\s*[:=]|\b(?:bearer|basic)\s+[a-z0-9+/_=-]{8,}|-----BEGIN [A-Z ]*PRIVATE KEY-----`)

func newHTTPResponseError(action string, req *http.Request, response *http.Response, cancel context.CancelFunc) *HTTPResponseError {
	if response.Request != nil {
		req = response.Request
	}
	endpoint := req.URL.Scheme + "://" + req.URL.Host + req.URL.EscapedPath()
	if len(endpoint) > 1024 {
		endpoint = strings.ToValidUTF8(endpoint[:1024], "") + "…"
	}
	details := HTTPResponseDetails{StatusCode: response.StatusCode, URL: endpoint}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if (mediaType == "text/plain" || mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")) && req.URL.User == nil {
		// An error page can keep its connection open. A preview must not wait
		// for the normal download timeout before reporting the HTTP status.
		timer := time.AfterFunc(2*time.Second, cancel)
		raw, err := io.ReadAll(io.LimitReader(response.Body, maxHTTPResponsePreview+1))
		timer.Stop()
		preview := strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) || r == '\n' || r == '\r' || r == '\t' {
				return r
			}
			return -1
		}, strings.ToValidUTF8(string(raw[:min(len(raw), maxHTTPResponsePreview)]), ""))
		if !credentialInResponse.MatchString(preview) && (req.URL.RawQuery == "" || !strings.Contains(preview, req.URL.RawQuery)) {
			details.Body = strings.TrimSpace(preview)
			details.Truncated = details.Body != "" && (len(raw) > maxHTTPResponsePreview || err != nil)
		}
	}
	return &HTTPResponseError{Details: details, action: action}
}
