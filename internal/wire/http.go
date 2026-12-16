// Package wire implements the bounded HTTP transport shared by the adapters.
package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any
type Config struct {
	Key, Endpoint string
	Models        map[string]ai.Capabilities
	Transport     http.RoundTripper
}
type Client struct {
	base    string
	headers http.Header
	client  *http.Client
	models  map[string]ai.Capabilities
}

var modelRE = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$")

func New(cfg Config, base, keyHeader, prefix string, headers http.Header, supported ai.Capabilities) (*Client, error) {
	if cfg.Endpoint != "" {
		base = cfg.Endpoint
	}
	u, e := url.Parse(base)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(cfg.Key) == "" || strings.ContainsAny(cfg.Key, "\r\n") || len(cfg.Models) == 0 {
		return nil, ai.ErrAuth
	}
	for name, c := range cfg.Models {
		if !modelRE.MatchString(name) || c.Streaming && !supported.Streaming || c.Structured && !supported.Structured || c.Tools && !supported.Tools || c.Embeddings && !supported.Embeddings || !c.Text && (c.Tools || c.Structured || c.Streaming) {
			return nil, ai.ErrUnsupported
		}
	}
	headers.Set(keyHeader, prefix+cfg.Key)
	headers.Set("Content-Type", "application/json")
	return &Client{strings.TrimRight(base, "/"), headers, &http.Client{Transport: cfg.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, maps.Clone(cfg.Models)}, nil
}
func (c *Client) Capabilities(name string) ai.Capabilities { return c.models[name] }
func (c *Client) Post(ctx context.Context, model, path string, b M) (*http.Response, error) {
	if _, ok := c.models[model]; !ok {
		return nil, ai.ErrUnsupported
	}
	data, e := json.Marshal(b)
	if e != nil {
		return nil, ai.ErrInvalid
	}
	req, e := http.NewRequestWithContext(ctx, "POST", c.base+path, bytes.NewReader(data))
	if e != nil {
		return nil, ai.ErrAuth
	}
	req.Header = c.headers.Clone()
	res, e := c.client.Do(req)
	if e != nil {
		return nil, lost(ctx)
	}
	if res.StatusCode == 200 {
		return res, nil
	}
	defer res.Body.Close()
	f := &ai.Failure{Kind: ai.ErrProvider, Status: res.StatusCode}
	switch res.StatusCode {
	case 400, 422:
		f.Kind = ai.ErrInvalid
	case 401, 403:
		f.Kind = ai.ErrAuth
	case 429:
		f.Kind = ai.ErrRateLimit
	case 503:
		f.Kind = ai.ErrTransient
	case 408, 500, 502, 504:
		f.Kind = ai.ErrAmbiguous
	}
	v := res.Header.Get("Retry-After")
	if n, e := strconv.ParseUint(v, 10, 32); e == nil {
		f.RetryAfter = time.Duration(n) * time.Second
	} else if t, e := http.ParseTime(v); e == nil {
		f.RetryAfter = max(0, time.Until(t))
	}
	return nil, rejected(ctx, res.Body, f)
}
func lost(ctx context.Context) error {
	if ctx.Err() != nil {
		return errors.Join(ai.ErrAmbiguous, ctx.Err())
	}
	return ai.ErrAmbiguous
}
func ID(r *http.Response) string {
	for _, k := range []string{"X-Request-ID", "Request-ID", "X-Goog-Request-ID"} {
		if s := r.Header.Get(k); s != "" {
			return s
		}
	}
	return ""
}
func (c *Client) JSON(ctx context.Context, m, path string, b M, out any) (string, error) {
	r, e := c.Post(ctx, m, path, b)
	if e != nil {
		return "", e
	}
	defer r.Body.Close()
	const limit = 8 << 20
	data, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil {
		return ID(r), lost(ctx)
	}
	if len(data) > limit {
		return ID(r), ai.ErrTruncated
	}
	if json.Unmarshal(data, out) != nil {
		return ID(r), ai.ErrProvider
	}
	return ID(r), nil
}

// Raw uses a fixed generation path. Only trusted application code should
// construct the body. Model selection cannot be overridden by the payload.
func (c *Client) Raw(ctx context.Context, model, path string, inject bool, b json.RawMessage) (json.RawMessage, error) {
	if !c.Capabilities(model).Text {
		return nil, ai.ErrUnsupported
	}
	parsed, e := ai.ParseJSON(b)
	m, ok := parsed.(map[string]any)
	if e != nil || !ok {
		return nil, ai.ErrInvalid
	}
	for k := range m {
		if strings.EqualFold(k, "model") || strings.EqualFold(k, "stream") {
			return nil, ai.ErrInvalid
		}
	}
	if inject {
		m["model"] = model
	}
	var out json.RawMessage
	_, e = c.JSON(ctx, model, path, m, &out)
	return out, e
}
