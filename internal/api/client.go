// Package api talks to the KekMail REST API (https://kekmail.com/api-docs).
package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is the public API.
const DefaultBase = "https://api.kekmail.com/v1"

const (
	requestTimeout = 30 * time.Second
	maxJSON        = 64 << 20
	// The server pings every 25 seconds; a stream that is silent for longer is dead.
	streamSilence = 60 * time.Second
)

// Error is a request the API refused, with its explanation.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// Temporary reports whether trying again later can help.
func Temporary(err error) bool {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500
	}
	return err != nil && !errors.Is(err, context.Canceled)
}

// Unauthorized reports whether the token was refused.
func Unauthorized(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized
}

// Client sends requests to one API.
type Client struct {
	Base      string
	UserAgent string
	http      *http.Client
}

// New checks base and returns a client for it. Tokens only travel over HTTPS, except to this machine.
func New(base, userAgent string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not a valid API address", base)
	}
	host := u.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, fmt.Errorf("the API address must start with https://")
	}
	return &Client{Base: strings.TrimRight(base, "/"), UserAgent: userAgent, http: &http.Client{}}, nil
}

func (c *Client) send(ctx context.Context, method, path, token string, body any, headers ...string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		// url.Error repeats the whole URL, which can hold a token (the event stream).
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("can't reach KekMail: %w", err)
	}
	return res, nil
}

func refusal(res *http.Response) error {
	var reply struct{ Error string }
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if json.Unmarshal(data, &reply) != nil || reply.Error == "" {
		reply.Error = "KekMail answered with an error (" + res.Status + "). Try again in a moment."
	}
	return &Error{Status: res.StatusCode, Message: reply.Error}
}

// Call sends a request and returns the "data" of the answer, and the server's time. headers are
// extra names and values, in pairs.
func (c *Client) Call(ctx context.Context, method, path, token string, body any, headers ...string) (json.RawMessage, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	res, err := c.send(ctx, method, path, token, body, headers...)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer res.Body.Close()
	now, err := http.ParseTime(res.Header.Get("Date"))
	if err != nil {
		now = time.Now()
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, now, refusal(res)
	}
	var reply struct {
		Success bool
		Error   string
		Data    json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxJSON)).Decode(&reply); err != nil {
		return nil, now, fmt.Errorf("can't read KekMail's answer: %w", err)
	}
	if !reply.Success {
		return nil, now, &Error{Status: http.StatusUnprocessableEntity, Message: reply.Error}
	}
	return reply.Data, now, nil
}

// Download copies a file (a message's source, an attachment) to w.
func (c *Client) Download(ctx context.Context, path, token string, w io.Writer) error {
	res, err := c.send(ctx, http.MethodGet, path, token, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return refusal(res)
	}
	_, err = io.Copy(w, res.Body)
	return err
}

// Listen follows the live stream of an address, or of all addresses of an account, until it breaks.
// It calls connected once, and arrived for each new email.
func (c *Client) Listen(ctx context.Context, token string, account bool, connected, arrived func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(streamSilence, cancel)
	defer watchdog.Stop()

	// The stream takes its token in the URL, like EventSource in a browser.
	name := "token"
	if account {
		name = "account_token"
	}
	res, err := c.send(ctx, http.MethodGet, "/events?"+name+"="+url.QueryEscape(token), "", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return refusal(res)
	}
	connected()
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		watchdog.Reset(streamSilence)
		if lines.Text() == "event: message" {
			arrived()
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
