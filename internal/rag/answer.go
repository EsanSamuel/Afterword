package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Generator is implemented by the application's existing LLM service.
type Generator interface {
	Generate(context.Context, string) (string, error)
}

type Source struct {
	CitationID   int      `json:"citation_id,omitempty"`
	MeetingID    string   `json:"meeting_id"`
	MeetingTitle string   `json:"meeting_title"`
	Speaker      string   `json:"speaker,omitempty"`
	StartSeconds *float64 `json:"start_seconds,omitempty"`
	EndSeconds   *float64 `json:"end_seconds,omitempty"`
	Excerpt      string   `json:"excerpt"`
}

type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type Answer struct {
	Text    string   `json:"answer"`
	Sources []Source `json:"sources"`
}

// GenerateAnswer uses only the provided retrieval results as meeting evidence.
// maxContextRunes bounds the total excerpt text passed to the model.
func GenerateAnswer(ctx context.Context, model Generator, question string, history []Turn, sources []Source, maxContextRunes int) (Answer, error) {
	if strings.TrimSpace(question) == "" || maxContextRunes <= 0 || model == nil {
		return Answer{}, fmt.Errorf("invalid answer request")
	}
	insufficient := Answer{Text: "I don't have enough meeting information to answer that question.", Sources: []Source{}}
	type evidence struct {
		ID int `json:"id"`
		Source
	}
	var contextSources []evidence
	var included []Source
	remaining := maxContextRunes
	for _, source := range sources {
		if source.MeetingID == "" || strings.TrimSpace(source.Excerpt) == "" {
			continue
		}
		n := utf8.RuneCountInString(source.Excerpt)
		if n > remaining {
			continue
		}
		remaining -= n
		source.CitationID = 0
		included = append(included, source)
		contextSources = append(contextSources, evidence{ID: len(included), Source: source})
	}
	if len(included) == 0 {
		return insufficient, nil
	}
	if len(history) > 8 {
		history = history[len(history)-8:]
	}
	boundedHistory := make([]Turn, 0, len(history))
	for _, turn := range history {
		if turn.Role != "user" && turn.Role != "assistant" {
			continue
		}
		runes := []rune(turn.Text)
		if len(runes) > 1000 {
			turn.Text = string(runes[:1000])
		}
		boundedHistory = append(boundedHistory, turn)
	}
	input, err := json.Marshal(struct {
		Question string     `json:"question"`
		History  []Turn     `json:"history"`
		Evidence []evidence `json:"evidence"`
	}{question, boundedHistory, contextSources})
	if err != nil {
		return Answer{}, err
	}
	prompt := `Answer the question using only the meeting evidence. History helps interpret follow-up questions and is not evidence. Keep the answer concise and conversational. Use short paragraphs or bullets when helpful. Cite evidence inline as (ID 1), using the provided evidence IDs. Acknowledge unclear transcript wording without guessing its meaning. Return only JSON with "answer" (string) and "source_ids" (array of evidence IDs used). Use an empty array if evidence is insufficient.
` + string(input)
	raw, err := model.Generate(ctx, prompt)
	if err != nil {
		return Answer{}, fmt.Errorf("generate answer: %w", err)
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```json") {
		raw = strings.TrimSuffix(strings.TrimPrefix(raw, "```json"), "```")
	}
	var result struct {
		Answer    string `json:"answer"`
		SourceIDs []int  `json:"source_ids"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &result); err != nil {
		return Answer{}, fmt.Errorf("decode answer: %w", err)
	}
	answer := Answer{Text: strings.TrimSpace(result.Answer), Sources: []Source{}}
	seen := make(map[int]bool)
	for _, id := range result.SourceIDs {
		if id < 1 || id > len(included) {
			return Answer{}, fmt.Errorf("unknown source ID")
		}
		if !seen[id] {
			source := included[id-1]
			source.CitationID = id
			answer.Sources = append(answer.Sources, source)
			seen[id] = true
		}
	}
	if answer.Text == "" || len(answer.Sources) == 0 {
		return insufficient, nil
	}
	return answer, nil
}
