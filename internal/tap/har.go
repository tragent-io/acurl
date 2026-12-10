package tap

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const truncatedComment = "truncated by acurl tap"

// HAR is the top-level HTTP Archive 1.2 document.
type HAR struct {
	Log HARLog `json:"log"`
}

// HARLog holds the HAR version, creator metadata, and recorded entries.
type HARLog struct {
	Version string     `json:"version"`
	Creator HARCreator `json:"creator"`
	Entries []HAREntry `json:"entries"`
}

// HARCreator identifies the tool that produced the archive.
type HARCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// HAREntry is one captured request/response pair in HAR 1.2 format.
type HAREntry struct {
	StartedDateTime string      `json:"startedDateTime"`
	Time            float64     `json:"time"`
	Request         HARRequest  `json:"request"`
	Response        HARResponse `json:"response"`
	Cache           HARCache    `json:"cache"`
	Timings         HARTimings  `json:"timings"`
	Comment         string      `json:"comment,omitempty"`
}

// HARRequest describes the outgoing HTTP request.
type HARRequest struct {
	Method      string         `json:"method"`
	URL         string         `json:"url"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []HARCookie    `json:"cookies"`
	Headers     []HARNameValue `json:"headers"`
	QueryString []HARNameValue `json:"queryString"`
	PostData    *HARPostData   `json:"postData,omitempty"`
	HeadersSize int64          `json:"headersSize"`
	BodySize    int64          `json:"bodySize"`
}

// HARPostData holds the captured request body.
type HARPostData struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
	Comment  string `json:"comment,omitempty"`
}

// HARResponse describes the incoming HTTP response.
type HARResponse struct {
	Status      int            `json:"status"`
	StatusText  string         `json:"statusText"`
	HTTPVersion string         `json:"httpVersion"`
	Cookies     []HARCookie    `json:"cookies"`
	Headers     []HARNameValue `json:"headers"`
	Content     HARContent     `json:"content"`
	RedirectURL string         `json:"redirectURL"`
	HeadersSize int64          `json:"headersSize"`
	BodySize    int64          `json:"bodySize"`
}

// HARContent holds the captured response body and its wire size.
type HARContent struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

// HARCookie represents an HTTP cookie in HAR 1.2.
type HARCookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HARNameValue represents a header or query parameter pair.
type HARNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HARCache holds cache state (empty object in HAR 1.2).
type HARCache struct{}

// HARTimings records request phase durations in milliseconds.
type HARTimings struct {
	Send    float64 `json:"send"`
	Wait    float64 `json:"wait"`
	Receive float64 `json:"receive"`
}

// ReadSession decodes JSON-lines exchanges produced by `acurl tap -w`.
func ReadSession(r io.Reader) ([]Exchange, error) {
	scanner := bufio.NewScanner(r)
	// Allow lines larger than the default 64KB token limit (bodies up to DefaultMaxBody*2+).
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var exchanges []Exchange
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var x Exchange
		if err := json.Unmarshal([]byte(line), &x); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		exchanges = append(exchanges, x)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return exchanges, nil
}

// ToHAR converts a slice of tap exchanges into a HAR 1.2 archive.
func ToHAR(exchanges []Exchange, version string) HAR {
	if version == "" {
		version = "dev"
	}
	entries := make([]HAREntry, 0, len(exchanges))
	for _, x := range exchanges {
		entries = append(entries, exchangeToHAREntry(x))
	}
	return HAR{
		Log: HARLog{
			Version: "1.2",
			Creator: HARCreator{
				Name:    "acurl tap",
				Version: version,
			},
			Entries: entries,
		},
	}
}

// WriteHAR writes exchanges as formatted HAR 1.2 JSON to w.
func WriteHAR(w io.Writer, exchanges []Exchange, version string) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(ToHAR(exchanges, version))
}

// WriteJSONL writes exchanges as JSON lines to w.
func WriteJSONL(w io.Writer, exchanges []Exchange) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, x := range exchanges {
		if err := enc.Encode(x); err != nil {
			return err
		}
	}
	return nil
}

func exchangeToHAREntry(x Exchange) HAREntry {
	ms := float64(x.Duration) / float64(time.Millisecond)
	if ms < 0 {
		ms = 0
	}

	req := HARRequest{
		Method:      x.Method,
		URL:         x.URL,
		HTTPVersion: "HTTP/1.1",
		Cookies:     []HARCookie{},
		Headers:     headersToHAR(x.ReqHeader),
		QueryString: queryToHAR(x.URL),
		HeadersSize: -1,
		BodySize:    x.ReqBody.Size,
	}
	if x.ReqBody.Text != "" || x.ReqBody.Size > 0 {
		mime := x.ReqHeader.Get("Content-Type")
		if mime == "" {
			mime = "application/octet-stream"
		}
		pd := &HARPostData{
			MimeType: mime,
			Text:     x.ReqBody.Text,
		}
		if x.ReqBody.Truncated {
			pd.Comment = truncatedComment
		}
		req.PostData = pd
	}

	statusText := http.StatusText(x.Status)
	if x.Status == 0 && x.Err != "" {
		statusText = x.Err
	}

	respMime := x.RespHeader.Get("Content-Type")
	if respMime == "" && (x.RespBody.Text != "" || x.RespBody.Size > 0) {
		respMime = "application/octet-stream"
	}

	content := HARContent{
		Size:     x.RespBody.Size,
		MimeType: respMime,
		Text:     x.RespBody.Text,
	}
	if x.RespBody.Truncated {
		content.Comment = truncatedComment
	}

	resp := HARResponse{
		Status:      x.Status,
		StatusText:  statusText,
		HTTPVersion: "HTTP/1.1",
		Cookies:     []HARCookie{},
		Headers:     headersToHAR(x.RespHeader),
		Content:     content,
		RedirectURL: x.RespHeader.Get("Location"),
		HeadersSize: -1,
		BodySize:    x.RespBody.Size,
	}

	var comments []string
	if x.Err != "" {
		comments = append(comments, "error: "+x.Err)
	}
	if x.Canceled {
		comments = append(comments, "canceled")
	}
	if x.Streaming {
		comments = append(comments, "stream")
	}

	return HAREntry{
		StartedDateTime: x.Start.UTC().Format(time.RFC3339Nano),
		Time:            ms,
		Request:         req,
		Response:        resp,
		Cache:           HARCache{},
		Timings: HARTimings{
			Send:    0,
			Wait:    ms,
			Receive: 0,
		},
		Comment: strings.Join(comments, "; "),
	}
}

func headersToHAR(h http.Header) []HARNameValue {
	if len(h) == 0 {
		return []HARNameValue{}
	}
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]HARNameValue, 0, len(keys))
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, HARNameValue{Name: k, Value: v})
		}
	}
	return out
}

func queryToHAR(rawURL string) []HARNameValue {
	u, err := url.Parse(rawURL)
	if err != nil || u.RawQuery == "" {
		return []HARNameValue{}
	}
	q := u.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]HARNameValue, 0, len(keys))
	for _, k := range keys {
		for _, v := range q[k] {
			out = append(out, HARNameValue{Name: k, Value: v})
		}
	}
	return out
}
