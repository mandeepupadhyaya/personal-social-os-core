package personalos

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AdminUserIdentity is the minimal identity record verified server-side for admin access.
type AdminUserIdentity struct {
	ID      string
	Email   string
	IsAdmin bool
}

// AdminConnectedPlatform is a non-sensitive summary of a user's connected social channel.
type AdminConnectedPlatform struct {
	Platform string `json:"platform"`
	Handle   string `json:"handle,omitempty"`
}

// AdminUserSummary is a human-readable, PII-minimized summary of a registered LIFTX user.
// Never includes password hashes, TOTP secrets, OAuth tokens, or raw session IDs.
type AdminUserSummary struct {
	Email             string                   `json:"email"`
	DisplayName       string                   `json:"display_name"`
	Username          string                   `json:"username,omitempty"`
	SignInMethod      string                   `json:"sign_in_method"`
	IsAdmin           bool                     `json:"is_admin"`
	EmailVerified     bool                     `json:"email_verified"`
	SignedUpAt        string                   `json:"signed_up_at"`
	LastActiveAt      string                   `json:"last_active_at,omitempty"`
	ConnectedAccounts int                      `json:"connected_accounts"`
	Platforms         []AdminConnectedPlatform `json:"platforms"`
}

// AdminSignInEvent is a human-readable recent sign-in entry (omits raw IP addresses and tokens).
type AdminSignInEvent struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	SignedInAt  string `json:"signed_in_at"`
	LastUsedAt  string `json:"last_used_at,omitempty"`
	Device      string `json:"device"`
}

// AdminOverview aggregates LIFTX user, session, and connected platform metrics for the owner dashboard.
type AdminOverview struct {
	GeneratedAt          string             `json:"generated_at"`
	TotalUsers           int                `json:"total_users"`
	ActiveUsers7d        int                `json:"active_users_7d"`
	ActiveUsers30d       int                `json:"active_users_30d"`
	NewUsers7d           int                `json:"new_users_7d"`
	ActiveSocialAccounts int                `json:"active_social_accounts"`
	PlatformCounts       map[string]int     `json:"platform_counts"`
	Users                []AdminUserSummary `json:"users"`
	RecentSignIns        []AdminSignInEvent `json:"recent_sign_ins"`
}

// GetAdminUserByID fetches the authoritative email and admin flag for a user ID from PostgreSQL.
func (r *Repository) GetAdminUserByID(ctx context.Context, userID string) (AdminUserIdentity, bool, error) {
	if r == nil || r.exec == nil {
		return AdminUserIdentity{}, false, errors.New("sql executor is nil")
	}
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return AdminUserIdentity{}, false, nil
	}
	var out AdminUserIdentity
	err := r.exec.QueryRowContext(
		ctx,
		`SELECT id, email, is_admin FROM users WHERE id = $1`,
		uid,
	).Scan(&out.ID, &out.Email, &out.IsAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminUserIdentity{}, false, nil
	}
	if err != nil {
		return AdminUserIdentity{}, false, err
	}
	return out, true, nil
}

// GetAdminOverview returns human-readable user totals, user directory, sign-in method,
// connected platform counts, and recent sign-ins without exposing tokens, password hashes,
// session IDs, or raw IP addresses.
func (r *Repository) GetAdminOverview(ctx context.Context) (AdminOverview, error) {
	if r == nil || r.exec == nil {
		return AdminOverview{}, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return AdminOverview{}, errors.New("sql executor does not support QueryContext")
	}

	out := AdminOverview{
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		PlatformCounts: map[string]int{},
		Users:          make([]AdminUserSummary, 0),
		RecentSignIns:  make([]AdminSignInEvent, 0),
	}

	if err := r.exec.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM users) AS total_users,
			(SELECT COUNT(DISTINCT user_id) FROM user_sessions WHERE COALESCE(last_used_at, created_at) >= NOW() - INTERVAL '7 days') AS active_7d,
			(SELECT COUNT(DISTINCT user_id) FROM user_sessions WHERE COALESCE(last_used_at, created_at) >= NOW() - INTERVAL '30 days') AS active_30d,
			(SELECT COUNT(*) FROM users WHERE created_at >= NOW() - INTERVAL '7 days') AS new_7d,
			(SELECT COUNT(*) FROM social_accounts WHERE is_active = true) AS active_accounts
	`).Scan(
		&out.TotalUsers,
		&out.ActiveUsers7d,
		&out.ActiveUsers30d,
		&out.NewUsers7d,
		&out.ActiveSocialAccounts,
	); err != nil {
		return AdminOverview{}, err
	}

	platRows, err := q.QueryContext(ctx, `
		SELECT LOWER(TRIM(platform)) AS plat, COUNT(*) AS cnt
		FROM social_accounts
		WHERE is_active = true
		GROUP BY LOWER(TRIM(platform))
	`)
	if err != nil {
		return AdminOverview{}, err
	}
	defer platRows.Close()
	for platRows.Next() {
		var plat string
		var cnt int
		if err := platRows.Scan(&plat, &cnt); err != nil {
			return AdminOverview{}, err
		}
		if plat != "" {
			out.PlatformCounts[plat] = cnt
		}
	}
	if err := platRows.Err(); err != nil {
		return AdminOverview{}, err
	}

	userRows, err := q.QueryContext(ctx, `
		SELECT
			u.email,
			COALESCE(u.display_name, ''),
			COALESCE(u.username, ''),
			CASE
				WHEN COALESCE(u.sign_in_method, '') <> '' THEN u.sign_in_method
				WHEN BOOL_OR(ui.id IS NOT NULL) THEN 'Google / SSO'
				WHEN COALESCE(u.password_hash, '') = '' THEN 'Google'
				ELSE 'Unrecorded'
			END AS sign_in_method,
			u.is_admin,
			(u.email_verified_at IS NOT NULL) AS email_verified,
			u.created_at,
			MAX(COALESCE(s.last_used_at, s.created_at)) AS last_active_at,
			COUNT(DISTINCT sa.id) FILTER (WHERE sa.is_active = true) AS connected_accounts,
			COALESCE(
				STRING_AGG(
					DISTINCT LOWER(TRIM(sa.platform)) || '|' || COALESCE(sa.account_username, ''),
					E'\n'
				) FILTER (WHERE sa.is_active = true),
				''
			) AS platforms_packed
		FROM users u
		LEFT JOIN user_identities ui ON ui.user_id = u.id
		LEFT JOIN user_sessions s ON s.user_id = u.id
		LEFT JOIN workspace_members wm ON wm.user_id = u.id AND wm.status = 'active'
		LEFT JOIN social_accounts sa ON sa.workspace_id = wm.workspace_id
		GROUP BY u.id, u.email, u.display_name, u.username, u.password_hash, u.sign_in_method, u.is_admin, u.email_verified_at, u.created_at
		ORDER BY u.created_at DESC
		LIMIT 250
	`)
	if err != nil {
		return AdminOverview{}, err
	}
	defer userRows.Close()
	for userRows.Next() {
		var (
			email           string
			displayName     string
			username        string
			signInMethod    string
			isAdmin         bool
			emailVerified   bool
			createdAt       time.Time
			lastActive      sql.NullTime
			connectedCount  int
			platformsPacked string
		)
		if err := userRows.Scan(
			&email,
			&displayName,
			&username,
			&signInMethod,
			&isAdmin,
			&emailVerified,
			&createdAt,
			&lastActive,
			&connectedCount,
			&platformsPacked,
		); err != nil {
			return AdminOverview{}, err
		}
		plats := make([]AdminConnectedPlatform, 0)
		if strings.TrimSpace(platformsPacked) != "" {
			for _, line := range strings.Split(platformsPacked, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				parts := strings.SplitN(line, "|", 2)
				p := strings.TrimSpace(parts[0])
				h := ""
				if len(parts) == 2 {
					h = strings.TrimSpace(parts[1])
				}
				if p != "" {
					plats = append(plats, AdminConnectedPlatform{Platform: p, Handle: h})
				}
			}
		}
		item := AdminUserSummary{
			Email:             email,
			DisplayName:       strings.TrimSpace(displayName),
			Username:          strings.TrimSpace(username),
			SignInMethod:      strings.TrimSpace(signInMethod),
			IsAdmin:           isAdmin,
			EmailVerified:     emailVerified,
			SignedUpAt:        createdAt.UTC().Format(time.RFC3339),
			ConnectedAccounts: connectedCount,
			Platforms:         plats,
		}
		if lastActive.Valid && !lastActive.Time.IsZero() {
			item.LastActiveAt = lastActive.Time.UTC().Format(time.RFC3339)
		}
		out.Users = append(out.Users, item)
	}
	if err := userRows.Err(); err != nil {
		return AdminOverview{}, err
	}

	signInRows, err := q.QueryContext(ctx, `
		SELECT
			u.email,
			COALESCE(u.display_name, ''),
			s.created_at,
			s.last_used_at,
			COALESCE(s.user_agent, '')
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		ORDER BY COALESCE(s.last_used_at, s.created_at) DESC
		LIMIT 30
	`)
	if err != nil {
		return AdminOverview{}, err
	}
	defer signInRows.Close()
	for signInRows.Next() {
		var (
			email       string
			displayName string
			createdAt   time.Time
			lastUsed    sql.NullTime
			ua          string
		)
		if err := signInRows.Scan(&email, &displayName, &createdAt, &lastUsed, &ua); err != nil {
			return AdminOverview{}, err
		}
		ev := AdminSignInEvent{
			Email:       email,
			DisplayName: strings.TrimSpace(displayName),
			SignedInAt:  createdAt.UTC().Format(time.RFC3339),
			Device:      summarizeUserAgent(ua),
		}
		if lastUsed.Valid && !lastUsed.Time.IsZero() {
			ev.LastUsedAt = lastUsed.Time.UTC().Format(time.RFC3339)
		}
		out.RecentSignIns = append(out.RecentSignIns, ev)
	}
	if err := signInRows.Err(); err != nil {
		return AdminOverview{}, err
	}

	return out, nil
}

func summarizeUserAgent(ua string) string {
	low := strings.ToLower(strings.TrimSpace(ua))
	if low == "" {
		return "Web Browser"
	}
	browser := "Browser"
	switch {
	case strings.Contains(low, "edg/"):
		browser = "Edge"
	case strings.Contains(low, "firefox/"):
		browser = "Firefox"
	case strings.Contains(low, "chrome/") || strings.Contains(low, "crios/"):
		browser = "Chrome"
	case strings.Contains(low, "safari/"):
		browser = "Safari"
	}
	osName := ""
	switch {
	case strings.Contains(low, "iphone") || strings.Contains(low, "ipad"):
		osName = "iOS"
	case strings.Contains(low, "android"):
		osName = "Android"
	case strings.Contains(low, "mac os x") || strings.Contains(low, "macintosh"):
		osName = "macOS"
	case strings.Contains(low, "windows"):
		osName = "Windows"
	case strings.Contains(low, "linux"):
		osName = "Linux"
	}
	if osName != "" {
		return browser + " on " + osName
	}
	return browser
}
