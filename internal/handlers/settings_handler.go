package handlers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/internal/hardware"
	"example.com/internal/modelsettings"
	"github.com/gin-gonic/gin"
)

type SettingsHandler struct {
	manager   *modelsettings.Manager
	active    modelsettings.Preferences
	embedding string
	provider  string
}

func NewSettingsHandler(manager *modelsettings.Manager, active modelsettings.Preferences, embedding, provider string) *SettingsHandler {
	return &SettingsHandler{manager: manager, active: active, embedding: embedding, provider: provider}
}

func (h *SettingsHandler) Models(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	models, err := h.manager.Models.List(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "disconnected", "error": "Ollama is unavailable"})
		return
	}
	saved, err := h.manager.Store.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read model preferences"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "connected", "models": models, "active": h.active, "saved": saved, "embedding": h.embedding, "provider": h.provider,
		"overrides": gin.H{"generation": os.Getenv("OLLAMA_MODEL") != "", "rag": os.Getenv("RAG_OLLAMA_MODEL") != ""}})
}

func (h *SettingsHandler) ModelInfo(c *gin.Context) {
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model name required"})
		return
	}
	info, err := h.manager.Models.Info(c.Request.Context(), name)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Could not read model information"})
		return
	}
	c.JSON(http.StatusOK, info)
}

func (h *SettingsHandler) PullModel(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" || len(req.Name) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model name required"})
		return
	}
	c.JSON(http.StatusAccepted, h.manager.StartPull(strings.TrimSpace(req.Name)))
}

func (h *SettingsHandler) PullStatus(c *gin.Context) {
	job, ok := h.manager.Job(c.Param("id"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Download not found"})
		return
	}
	if job.State == "failed" {
		job.Error = "Model download failed"
	}
	c.JSON(http.StatusOK, job)
}

func (h *SettingsHandler) CancelPull(c *gin.Context) {
	if !h.manager.Cancel(c.Param("id")) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Download not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *SettingsHandler) DeleteModel(c *gin.Context) {
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model name required"})
		return
	}
	if name == h.active.Generation || name == h.active.RAG || name == h.embedding {
		c.JSON(http.StatusConflict, gin.H{"error": "This model is currently configured"})
		return
	}
	if err := h.manager.Models.Delete(c.Request.Context(), name); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Could not delete model"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *SettingsHandler) SaveModels(c *gin.Context) {
	if h.provider != "ollama" {
		c.JSON(http.StatusConflict, gin.H{"error": "Model preferences apply to the Ollama provider"})
		return
	}
	var p modelsettings.Preferences
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preferences"})
		return
	}
	if err := h.manager.SavePreferences(c.Request.Context(), p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"saved": p, "restart_required": true})
}

func (h *SettingsHandler) Hardware(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	c.JSON(http.StatusOK, hardware.Read(ctx))
}
