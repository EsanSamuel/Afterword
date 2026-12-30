package chat

import (
	"context"
	"encoding/json"
	"time"

	"example.com/internal/rag"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Conversation struct {
	ID        uuid.UUID  `json:"id"`
	MeetingID *uuid.UUID `json:"meeting_id,omitempty"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type Message struct {
	ID        uuid.UUID    `json:"id"`
	Role      string       `json:"role"`
	Text      string       `json:"text"`
	Sources   []rag.Source `json:"sources"`
	CreatedAt time.Time    `json:"created_at"`
}

type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) Create(ctx context.Context, user, org uuid.UUID, meeting *uuid.UUID, title string) (Conversation, error) {
	var c Conversation
	err := s.pool.QueryRow(ctx, `INSERT INTO ai_conversations (user_id, organization_id, meeting_id, title)
	SELECT $1,$2,$3::uuid,$4 WHERE $3::uuid IS NULL OR EXISTS
	(SELECT 1 FROM meetings WHERE id=$3 AND organization_id=$2)
	RETURNING id, meeting_id, title, created_at, updated_at`, user, org, meeting, title).
		Scan(&c.ID, &c.MeetingID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (s *Store) List(ctx context.Context, user, org uuid.UUID, meeting *uuid.UUID) ([]Conversation, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, meeting_id, title, created_at, updated_at FROM ai_conversations
 WHERE user_id=$1 AND organization_id=$2 AND meeting_id IS NOT DISTINCT FROM $3::uuid ORDER BY updated_at DESC, id`, user, org, meeting)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Conversation{}
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.MeetingID, &c.Title, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func (s *Store) Get(ctx context.Context, user, org, id uuid.UUID) (Conversation, error) {
	var c Conversation
	err := s.pool.QueryRow(ctx, `SELECT id,meeting_id,title,created_at,updated_at FROM ai_conversations
 WHERE id=$1 AND user_id=$2 AND organization_id=$3`, id, user, org).
		Scan(&c.ID, &c.MeetingID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (s *Store) Messages(ctx context.Context, user, org, id uuid.UUID) ([]Message, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id,m.role,m.body,m.sources,m.created_at FROM ai_messages m
 JOIN ai_conversations c ON c.id=m.conversation_id WHERE c.id=$1 AND c.user_id=$2 AND c.organization_id=$3
 ORDER BY m.created_at,m.id`, id, user, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Message{}
	for rows.Next() {
		var m Message
		var sources []byte
		if err := rows.Scan(&m.ID, &m.Role, &m.Text, &sources, &m.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(sources, &m.Sources); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

func (s *Store) Append(ctx context.Context, user, org, id uuid.UUID, role, body string, sources []rag.Source) (Message, error) {
	var m Message
	if sources == nil {
		sources = []rag.Source{}
	}
	data, err := json.Marshal(sources)
	if err != nil {
		return m, err
	}
	// Update the conversation and append the message in one statement.
	err = s.pool.QueryRow(ctx, `WITH conversation AS (
 UPDATE ai_conversations SET updated_at=now() WHERE id=$1 AND user_id=$2 AND organization_id=$3 RETURNING id
 ) INSERT INTO ai_messages (conversation_id,role,body,sources)
 SELECT id,$4,$5,$6::jsonb FROM conversation RETURNING id,role,body,created_at`, id, user, org, role, body, data).
		Scan(&m.ID, &m.Role, &m.Text, &m.CreatedAt)
	m.Sources = sources
	return m, err
}
