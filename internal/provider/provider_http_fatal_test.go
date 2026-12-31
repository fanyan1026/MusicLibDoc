package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type providerRoundTripFunc func(*http.Request) (*http.Response, error)

func (f providerRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type failingReadBody struct{}

func (failingReadBody) Read([]byte) (int, error) { return 0, errors.New("body read failed") }
func (failingReadBody) Close() error             { return nil }

func TestDoOnceBodyFailuresAreFatal(t *testing.T) {
	ctx := context.Background()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/a", nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		body io.ReadCloser
		want string
	}{
		{name: "read-error", body: failingReadBody{}, want: "body read failed"},
		{name: "too-large", body: io.NopCloser(bytes.NewReader(make([]byte, CoverEmbedMax+1))), want: "响应体超过"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cl := &http.Client{Transport: providerRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: tc.body}, nil
			})}
			_, _, err, fatal := doOnce(ctx, cl, req, "https://example.com/a")
			if !fatal || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("响应体读取失败应直接失败且不重试：err=%v fatal=%v", err, fatal)
			}
		})
	}
}
