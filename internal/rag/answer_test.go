package rag

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type testGenerator struct {
	response string
	err      error
	prompt   string
}

func (g *testGenerator) Generate(_ context.Context, prompt string) (string, error) {
	g.prompt = prompt
	return g.response, g.err
}

func TestGenerateAnswer(t *testing.T) {
	model := &testGenerator{response: `{"answer":"Pat owns delivery.","source_ids":[1,1]}`}
	sources := []Source{{MeetingID: "meeting-1", MeetingTitle: "Planning", Excerpt: "Pat owns delivery."}}
	answer, err := GenerateAnswer(context.Background(), model, "Who owns delivery?", []Turn{{Role: "user", Text: "What was decided?"}}, sources, 100)
	if err != nil || len(answer.Sources) != 1 || answer.Text != "Pat owns delivery." {
		t.Fatalf("answer=%+v err=%v", answer, err)
	}
	if !strings.Contains(model.prompt, "What was decided?") {
		t.Fatal("missing follow-up context")
	}
}

func TestGenerateAnswerMissingAndInvalidSources(t *testing.T) {
	model := &testGenerator{response: `{"answer":"Invented","source_ids":[2]}`}
	answer, err := GenerateAnswer(context.Background(), model, "Question", nil, nil, 20)
	if err != nil || len(answer.Sources) != 0 || model.prompt != "" {
		t.Fatal("expected insufficient context without generation")
	}
	_, err = GenerateAnswer(context.Background(), model, "Question", nil, []Source{{MeetingID: "1", Excerpt: "text"}}, 20)
	if err == nil {
		t.Fatal("expected unknown citation error")
	}
	model.err = errors.New("unavailable")
	_, err = GenerateAnswer(context.Background(), model, "Question", nil, []Source{{MeetingID: "1", Excerpt: "text"}}, 20)
	if err == nil {
		t.Fatal("expected generation error")
	}
}

func TestAnswerPreservesCitationNumbers(t *testing.T) {
	model := &testGenerator{response: `{"answer":"Second source (ID 2).","source_ids":[2]}`}
	answer, err := GenerateAnswer(context.Background(), model, "Question", nil, []Source{
		{MeetingID: "first", Excerpt: "First"},
		{MeetingID: "second", Excerpt: "Second"},
	}, 100)
	if err != nil || len(answer.Sources) != 1 || answer.Sources[0].CitationID != 2 {
		t.Fatalf("answer=%+v err=%v", answer, err)
	}
}
