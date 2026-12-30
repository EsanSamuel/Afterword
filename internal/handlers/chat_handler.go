package handlers

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"example.com/internal/chat"
	"example.com/internal/middleware"
	"example.com/internal/rag"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type ChatHandler struct{ store *chat.Store }

func NewChatHandler(store *chat.Store) *ChatHandler { return &ChatHandler{store: store} }

func chatIdentity(c *gin.Context) (uuid.UUID, uuid.UUID, bool) {
	org, err := getOrganizationID(c)
	value, ok := c.Get(middleware.UserIDKey)
	var user uuid.UUID
	if ok {
		switch id := value.(type) {
		case uuid.UUID:
			user = id
		case pgtype.UUID:
			if id.Valid {
				user = uuid.UUID(id.Bytes)
			}
		case string:
			user, _ = uuid.Parse(id)
		}
	}
	if err != nil || org == uuid.Nil || user == uuid.Nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Session identity unavailable"})
		return uuid.Nil, uuid.Nil, false
	}
	return user, org, true
}

func chatFailure(c *gin.Context, err error) {
	if err == pgx.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "Conversation or meeting not found"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not save or load chat history"})
}

func (h *ChatHandler) List(c *gin.Context) {
	user, org, ok := chatIdentity(c)
	if !ok {
		return
	}
	var meeting *uuid.UUID
	if raw := c.Query("meeting_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid meeting ID"})
			return
		}
		meeting = &id
	}
	rows, err := h.store.List(c.Request.Context(), user, org, meeting)
	if err != nil {
		chatFailure(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func (h *ChatHandler) Create(c *gin.Context) {
	user, org, ok := chatIdentity(c)
	if !ok {
		return
	}
	var req struct {
		MeetingID *uuid.UUID `json:"meeting_id"`
		Title     string     `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Title) == "" || utf8.RuneCountInString(req.Title) > 120 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A title of up to 120 characters is required"})
		return
	}
	row, err := h.store.Create(c.Request.Context(), user, org, req.MeetingID, strings.TrimSpace(req.Title))
	if err != nil {
		chatFailure(c, err)
		return
	}
	c.JSON(http.StatusCreated, row)
}

func (h *ChatHandler) Get(c *gin.Context) {
	user, org, ok := chatIdentity(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid conversation ID"})
		return
	}
	row, err := h.store.Get(c.Request.Context(), user, org, id)
	if err != nil {
		chatFailure(c, err)
		return
	}
	messages, err := h.store.Messages(c.Request.Context(), user, org, id)
	if err != nil {
		chatFailure(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"conversation": row, "messages": messages})
}

func (h *ChatHandler) Append(c *gin.Context) {
	user, org, ok := chatIdentity(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid conversation ID"})
		return
	}
	var req struct {
		Role    string       `json:"role"`
		Text    string       `json:"text"`
		Sources []rag.Source `json:"sources"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Role != "user" && req.Role != "assistant") || strings.TrimSpace(req.Text) == "" || utf8.RuneCountInString(req.Text) > 100000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chat message"})
		return
	}
	row, err := h.store.Append(c.Request.Context(), user, org, id, req.Role, req.Text, req.Sources)
	if err != nil {
		chatFailure(c, err)
		return
	}
	c.JSON(http.StatusCreated, row)
}
