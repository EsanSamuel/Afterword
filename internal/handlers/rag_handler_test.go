package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/internal/rag"
	"github.com/gin-gonic/gin"
)

type ragTestModel struct{}

func (ragTestModel) Generate(context.Context, string) (string, error) {
	return `{"answer":"Pat owns delivery.","source_ids":[1]}`, nil
}

func TestRAGAsk(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, err := rag.NewService(ragTestModel{}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/rag/ask", NewRAGHandler(svc).Ask)
	for _, tc := range []struct {
		body     string
		status   int
		contains string
	}{
		{`{"question":"Who owns delivery?","sources":[{"meeting_id":"m1","excerpt":"Pat owns delivery."}]}`, http.StatusOK, "Pat owns delivery."},
		{`{"question":""}`, http.StatusBadRequest, "Question must"},
		{`{"question":"Who?"}`, http.StatusOK, "enough meeting information"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/rag/ask", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != tc.status || !strings.Contains(res.Body.String(), tc.contains) {
			t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
		}
	}
}
