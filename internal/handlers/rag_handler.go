package handlers

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"example.com/internal/rag"
	"github.com/gin-gonic/gin"
)

type RAGHandler struct{ service *rag.Service }

func NewRAGHandler(service *rag.Service) *RAGHandler { return &RAGHandler{service: service} }

// Ask answers using the context supplied in the request. It does not search storage.
func (h *RAGHandler) Ask(c *gin.Context) {
	var req rag.AskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if strings.TrimSpace(req.Question) == "" || utf8.RuneCountInString(req.Question) > 4000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Question must contain between 1 and 4000 characters"})
		return
	}
	answer, err := h.service.Ask(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Could not generate an answer"})
		return
	}
	c.JSON(http.StatusOK, answer)
}
