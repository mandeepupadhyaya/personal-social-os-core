package tokenmanager

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/uptrace/bun"
)

const (
	refreshLeadTime          = 5 * time.Minute
	mediumRefreshLeadTime    = 24 * time.Hour
	longLivedRefreshLeadTime = 7 * 24 * time.Hour
	minProactiveRefreshAge   = 24 * time.Hour
)

// adaptiveRefreshLeadTime schedules refresh well ahead of expiry for long-lived
// credentials (e.g. 60-day Instagram, Threads, and LinkedIn tokens refresh at
// Day 53 instead of Day 59 23:55) so transient outages or deploys never let an
// active user's token expire permanently.
func adaptiveRefreshLeadTime(now, expiresAt time.Time) time.Duration {
	remaining := expiresAt.Sub(now)
	switch {
	case remaining >= 14*24*time.Hour:
		return longLivedRefreshLeadTime
	case remaining >= 3*24*time.Hour:
		return mediumRefreshLeadTime
	default:
		return refreshLeadTime
	}
}

// shouldProactivelyRefresh returns true when a credential is within 5 minutes
// of expiry, or (once at least 24 hours old, satisfying Meta's minimum age for
// ig_refresh_token / th_refresh_token) within 7 days of expiry.
func shouldProactivelyRefresh(now, expiresAt, issuedAt time.Time) bool {
	if expiresAt.IsZero() {
		return false
	}
	if expiresAt.Before(now.Add(refreshLeadTime)) {
		return true
	}
	if !issuedAt.IsZero() && now.Sub(issuedAt) >= minProactiveRefreshAge && expiresAt.Before(now.Add(longLivedRefreshLeadTime)) {
		return true
	}
	return false
}

type refreshJobPayload struct {
	GrantID   string `json:"grant_id,omitempty"`
	AccountID string `json:"account_id"`
}

type RefreshJobTarget struct {
	GrantID   string
	AccountID string
}

func ScheduleGrantRefreshJob(ctx context.Context, db *bun.DB, grantID string, expiresAt time.Time) error {
	return scheduleRefreshJob(ctx, db, refreshJobPayload{GrantID: grantID}, expiresAt)
}

// ScheduleRefreshJob retains compatibility with pre-073 jobs and test
// fixtures. New runtime scheduling is grant-scoped.
func ScheduleRefreshJob(ctx context.Context, db *bun.DB, accountID string, expiresAt time.Time) error {
	return scheduleRefreshJob(ctx, db, refreshJobPayload{AccountID: accountID}, expiresAt)
}

func scheduleRefreshJob(ctx context.Context, db *bun.DB, target refreshJobPayload, expiresAt time.Time) error {
	if db == nil || (target.GrantID == "" && target.AccountID == "") || expiresAt.IsZero() {
		return nil
	}

	payloadBytes, err := json.Marshal(target)
	if err != nil {
		return err
	}
	payload := string(payloadBytes)

	now := time.Now().UTC()
	runAt := expiresAt.Add(-adaptiveRefreshLeadTime(now, expiresAt))
	if runAt.Before(now) {
		runAt = now
	}

	return db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		workspaceID, err := refreshTargetWorkspace(txCtx, tx, target)
		if err != nil {
			return err
		}
		if err := organizationguard.LockWorkspace(txCtx, tx, workspaceID); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*models.Job)(nil)).
			Where("type = ?", jobregistry.TypeRefreshToken).
			Where("status = ?", "pending").
			Where("payload = ?", payload).
			Exec(txCtx); err != nil {
			return err
		}
		_, _, err = jobregistry.Enqueue(txCtx, tx, jobregistry.Spec{Type: jobregistry.TypeRefreshToken, Payload: payload, RunAt: runAt})
		return err
	})
}

func refreshTargetWorkspace(ctx context.Context, db bun.IDB, target refreshJobPayload) (string, error) {
	var workspaceID string
	query := db.NewSelect()
	if target.GrantID != "" {
		query = query.Model((*models.OAuthGrant)(nil)).Column("workspace_id").Where("id = ?", target.GrantID)
	} else {
		query = query.Model((*models.SocialAccount)(nil)).Column("workspace_id").Where("id = ?", target.AccountID)
	}
	return workspaceID, query.Scan(ctx, &workspaceID)
}

func CancelGrantRefreshJobs(ctx context.Context, db bun.IDB, grantID string) error {
	if db == nil || grantID == "" {
		return nil
	}
	payloadBytes, err := json.Marshal(refreshJobPayload{GrantID: grantID})
	if err != nil {
		return err
	}
	_, err = db.NewDelete().Model((*models.Job)(nil)).
		Where("type = ? AND status = ? AND payload = ?", jobregistry.TypeRefreshToken, jobregistry.StatusPending, string(payloadBytes)).
		Exec(ctx)
	return err
}

func ParseRefreshJobPayload(payload string) (RefreshJobTarget, error) {
	var jobPayload refreshJobPayload
	if err := json.Unmarshal([]byte(payload), &jobPayload); err != nil {
		return RefreshJobTarget{}, err
	}
	return RefreshJobTarget(jobPayload), nil
}
