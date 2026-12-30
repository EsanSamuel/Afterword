package rag

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Service generates answers from meeting excerpts supplied by its caller.
type Service struct {
	model           Generator
	maxContextRunes int
}

func NewService(model Generator, maxContextRunes int) (*Service, error) {
	if model == nil || maxContextRunes <= 0 {
		return nil, fmt.Errorf("invalid RAG service configuration")
	}
	return &Service{model: model, maxContextRunes: maxContextRunes}, nil
}

type AskRequest struct {
	Question string   `json:"question"`
	History  []Turn   `json:"history,omitempty"`
	Sources  []Source `json:"sources,omitempty"`
}

func (s *Service) Ask(ctx context.Context, req AskRequest) (Answer, error) {
	if strings.TrimSpace(req.Question) == "" || utf8.RuneCountInString(req.Question) > 4000 {
		return Answer{}, fmt.Errorf("question must contain between 1 and 4000 characters")
	}
	return GenerateAnswer(ctx, s.model, req.Question, req.History, req.Sources, s.maxContextRunes)
}
