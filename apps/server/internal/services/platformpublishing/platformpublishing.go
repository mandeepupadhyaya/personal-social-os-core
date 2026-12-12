package platformpublishing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

var ErrPaused = errors.New("platform publishing is paused")

func Settings(ctx context.Context, db bun.IDB, workspaceID string) (available, paused []string, err error) {
	var workspace models.Workspace
	if err := db.NewSelect().Model(&workspace).
		Column("publishing_paused_platforms").
		Where("id = ?", workspaceID).
		Scan(ctx); err != nil {
		return nil, nil, fmt.Errorf("load workspace platform publishing settings: %w", err)
	}

	if err := json.Unmarshal([]byte(workspace.PublishingPausedPlatformsJSON), &paused); err != nil {
		return nil, nil, fmt.Errorf("decode workspace platform publishing settings: %w", err)
	}
	if paused == nil {
		paused = []string{}
	}
	sort.Strings(paused)

	var connected []string
	if err := db.NewSelect().Model((*models.SocialAccount)(nil)).
		ColumnExpr("DISTINCT platform").
		Where("workspace_id = ? AND is_active = ?", workspaceID, true).
		OrderExpr("platform ASC").
		Scan(ctx, &connected); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("load connected workspace platforms: %w", err)
	}

	platforms := make(map[string]struct{}, len(connected)+len(paused))
	for _, platform := range connected {
		if platform != "" {
			platforms[platform] = struct{}{}
		}
	}
	for _, platform := range paused {
		if platform != "" {
			platforms[platform] = struct{}{}
		}
	}
	available = make([]string, 0, len(platforms))
	for platform := range platforms {
		available = append(available, platform)
	}
	sort.Strings(available)
	return available, paused, nil
}

func IsPaused(ctx context.Context, db bun.IDB, workspaceID, platform string) (bool, error) {
	var paused bool
	err := db.NewRaw(`
		SELECT jsonb_exists(publishing_paused_platforms, ?)
		FROM workspaces
		WHERE id = ?
	`, platform, workspaceID).Scan(ctx, &paused)
	if err != nil {
		return false, fmt.Errorf("check platform publishing pause: %w", err)
	}
	return paused, nil
}

func IsAccountPaused(ctx context.Context, db bun.IDB, workspaceID, accountID string) (bool, error) {
	var paused bool
	err := db.NewRaw(`
		SELECT jsonb_exists(workspace.publishing_paused_platforms, account.platform)
		FROM workspaces AS workspace
		JOIN social_accounts AS account ON account.workspace_id = workspace.id
		WHERE workspace.id = ? AND account.id = ?
	`, workspaceID, accountID).Scan(ctx, &paused)
	if err != nil {
		return false, fmt.Errorf("check account platform publishing pause: %w", err)
	}
	return paused, nil
}

func IsRenditionPaused(ctx context.Context, db bun.IDB, renditionID string) (bool, error) {
	var paused bool
	err := db.NewRaw(`
		SELECT jsonb_exists(workspace.publishing_paused_platforms, rendition.platform)
		FROM renditions AS rendition
		JOIN publications AS publication ON publication.id = rendition.publication_id
		JOIN workspaces AS workspace ON workspace.id = publication.workspace_id
		WHERE rendition.id = ?
	`, renditionID).Scan(ctx, &paused)
	if err != nil {
		return false, fmt.Errorf("check rendition platform publishing pause: %w", err)
	}
	return paused, nil
}
