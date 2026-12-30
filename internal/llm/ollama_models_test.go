package llm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type modelRoundTripper func(*http.Request) (*http.Response, error)

func (f modelRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOllamaModels(t *testing.T) {
	models := NewOllamaModels("http://ollama.test")
	models.service.client.Transport = modelRoundTripper(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/tags":
			body = `{"models":[{"name":"demo:latest","size":123}]}`
		case "/api/show":
			body = `{"capabilities":["completion"]}`
		case "/api/pull":
			body = "{\"status\":\"downloading\",\"total\":10,\"completed\":5}\n{\"status\":\"success\"}\n"
		case "/api/delete":
			body = `{}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	list, err := models.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Name != "demo:latest" {
		t.Fatalf("list=%v err=%v", list, err)
	}
	info, err := models.Info(context.Background(), "demo:latest")
	if err != nil || len(info.Capabilities) != 1 {
		t.Fatalf("info=%v err=%v", info, err)
	}
	count := 0
	if err := models.Pull(context.Background(), "demo:latest", func(PullProgress) { count++ }); err != nil || count != 2 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if err := models.Delete(context.Background(), "demo:latest"); err != nil {
		t.Fatal(err)
	}
}
