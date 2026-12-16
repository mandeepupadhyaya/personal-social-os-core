package oauthstate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

const (
	challengeType = "oauth_state"
	defaultTTL    = 10 * time.Minute
)

type Store struct {
	db  *bun.DB
	ttl time.Duration
}

type Payload struct {
	UserID          string `json:"user_id"`
	WorkspaceID     string `json:"workspace_id"`
	Platform        string `json:"platform"`
	ServerName      string `json:"server_name,omitempty"`
	ExecutionIntent string `json:"execution_intent"`
	CodeVerifier    string `json:"code_verifier,omitempty"`
}

func NewStore(db *bun.DB) *Store {
	return &Store{db: db, ttl: defaultTTL}
}

func (s *Store) Create(ctx context.Context, payload Payload) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	state := uuid.NewString()
	challenge := &models.AuthChallenge{
		ID:        state,
		UserID:    payload.UserID,
		Type:      challengeType,
		Payload:   string(raw),
		ExpiresAt: time.Now().UTC().Add(s.ttl),
		CreatedAt: time.Now().UTC(),
	}

	if _, err := s.db.NewInsert().Model(challenge).Exec(ctx); err != nil {
		return "", err
	}

	return state, nil
}

func (s *Store) CreateWithState(ctx context.Context, state string, payload Payload) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	challenge := &models.AuthChallenge{ID: state, UserID: payload.UserID, Type: challengeType, Payload: string(raw), ExpiresAt: time.Now().UTC().Add(s.ttl), CreatedAt: time.Now().UTC()}
	_, err = s.db.NewInsert().Model(challenge).Exec(ctx)
	return err
}

func (s *Store) Consume(ctx context.Context, state string) (*Payload, error) {
	challenge := new(models.AuthChallenge)
	if err := s.db.NewDelete().
		Model(challenge).
		Where("id = ?", state).
		Where("type = ?", challengeType).
		Returning("*").
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrInvalidState
		}
		return nil, err
	}

	if time.Now().UTC().After(challenge.ExpiresAt) {
		return nil, ErrExpiredState
	}

	var payload Payload
	if err := json.Unmarshal([]byte(challenge.Payload), &payload); err != nil {
		return nil, err
	}

	return &payload, nil
}

// ConsumeLatestForPlatform atomically consumes the most recent unexpired OAuth
// state for a given platform created within maxAge. Used as a narrow fallback
// when Meta's Facebook Login for Business Unified Login (config_id) dialog
// omits or alters the state parameter on callback redirect.
func (s *Store) ConsumeLatestForPlatform(ctx context.Context, platformName, userID string, maxAge time.Duration) (*Payload, error) {
	now := time.Now().UTC()
	var challenges []models.AuthChallenge
	q := s.db.NewSelect().
		Model(&challenges).
		Where("type = ?", challengeType).
		Where("expires_at > ?", now).
		Where("created_at >= ?", now.Add(-maxAge)).
		OrderExpr("created_at DESC").
		Limit(10)
	if userID != "" {
		q = q.Where("user_id = ?", userID)
	}
	if err := q.Scan(ctx); err != nil {
		return nil, err
	}

	for _, candidate := range challenges {
		var payload Payload
		if err := json.Unmarshal([]byte(candidate.Payload), &payload); err != nil {
			continue
		}
		if payload.Platform != platformName {
			continue
		}
		consumed, err := s.Consume(ctx, candidate.ID)
		if err == nil {
			return consumed, nil
		}
		if !errors.Is(err, ErrInvalidState) {
			return nil, err
		}
	}
	return nil, ErrInvalidState
}

var (
	ErrInvalidState = errors.New("invalid oauth state")
	ErrExpiredState = errors.New("expired oauth state")
)
