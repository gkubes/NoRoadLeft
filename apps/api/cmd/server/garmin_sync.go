package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

const (
	garminActivityPath   = "/api/v1/garmin/activity-files"
	garminBackfillWindow = 30 * 24 * time.Hour
)

var validWebhookKey = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`).MatchString

const garminSyncSchema = `
	ALTER TABLE garmin_links
		ADD COLUMN IF NOT EXISTS sync_due timestamptz,
		ADD COLUMN IF NOT EXISTS sync_through bigint NOT NULL DEFAULT 0,
		ADD COLUMN IF NOT EXISTS sync_end bigint NOT NULL DEFAULT 0,
		ADD COLUMN IF NOT EXISTS history_before bigint,
		ADD COLUMN IF NOT EXISTS history_floor bigint,
		ADD COLUMN IF NOT EXISTS history_due timestamptz;
	CREATE INDEX IF NOT EXISTS garmin_links_history_due ON garmin_links (history_due)
		WHERE history_due IS NOT NULL;
	UPDATE garmin_links SET sync_due = now() + make_interval(secs =>
		(hashtextextended(user_id, 0) & 2147483647) % 86400)
	WHERE sync_due IS NULL;
	CREATE INDEX IF NOT EXISTS garmin_links_sync_due ON garmin_links (sync_due);
	CREATE TABLE IF NOT EXISTS garmin_activity_jobs (
		user_id text NOT NULL REFERENCES garmin_links(user_id) ON DELETE CASCADE,
		activity_id bigint NOT NULL,
		callback bytea NOT NULL,
		due timestamptz NOT NULL DEFAULT now(),
		expires timestamptz NOT NULL DEFAULT now() + interval '24 hours',
		PRIMARY KEY (user_id, activity_id)
	);
	CREATE INDEX IF NOT EXISTS garmin_activity_jobs_due ON garmin_activity_jobs (due);
`

type garminActivityPing struct {
	_            struct{} `additionalProperties:"true"`
	UserID       string   `json:"userId" minLength:"1" maxLength:"256"`
	ActivityID   int64    `json:"activityId" minimum:"1"`
	CallbackURL  string   `json:"callbackURL" format:"uri" minLength:"1" maxLength:"4096"`
	FileType     string   `json:"fileType" minLength:"1" maxLength:"16"`
	ActivityType string   `json:"activityType" minLength:"1" maxLength:"64"`
}

type garminActivityInput struct {
	Key  string `query:"key" required:"true" minLength:"32" maxLength:"128" pattern:"^[A-Za-z0-9_-]+$"`
	Body struct {
		Files []garminActivityPing `json:"activityFiles" minItems:"1" maxItems:"1000" nullable:"false"`
	}
}

func validGarminDownload(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "apis.garmin.com" &&
		u.User == nil && u.Path == "/wellness-api/rest/activityFile" && u.RawPath == "" &&
		u.Fragment == "" && u.Query().Get("id") != "" && u.Query().Get("token") != ""
}

func isGarminWalk(kind string) bool {
	switch kind {
	case "WALKING", "CASUAL_WALKING", "SPEED_WALKING", "HIKING":
		return true
	default:
		return false
	}
}

func registerGarminActivityFiles(api huma.API, store *userExploration) {
	api.OpenAPI().Components.SecuritySchemes["garminActivityWebhookKey"] = &huma.SecurityScheme{
		Type: "apiKey", In: "query", Name: "key",
	}
	huma.Register(api, huma.Operation{
		OperationID: "receive-garmin-activity-files", Method: http.MethodPost, Path: garminActivityPath,
		Summary: "Queue Garmin Activity File notifications", Tags: []string{"garmin"},
		Description:   "Requires the configured webhook key. Downloads must use the Garmin Activity File HTTPS endpoint with an ID and token. Queues walking and hiking FIT or GPX files for linked accounts.",
		DefaultStatus: http.StatusOK, MaxBodyBytes: 1 << 20,
		Security: []map[string][]string{{"garminActivityWebhookKey": {}}},
		Errors:   []int{http.StatusUnauthorized, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *garminActivityInput) (*struct{}, error) {
		g := store.garmin
		if g == nil || g.webhookKey == "" || subtle.ConstantTimeCompare([]byte(in.Key), []byte(g.webhookKey)) != 1 {
			return nil, huma.Error401Unauthorized("Invalid Garmin webhook key")
		}
		for i, file := range in.Body.Files {
			if !validGarminDownload(file.CallbackURL) {
				return nil, huma.Error422UnprocessableEntity("Invalid Garmin callback URL", &huma.ErrorDetail{
					Location: fmt.Sprintf("body.activityFiles[%d].callbackURL", i), Message: "Expected a Garmin Activity File download URL",
				})
			}
		}
		if err := g.queueActivityFiles(ctx, in.Body.Files); err != nil {
			return nil, huma.Error503ServiceUnavailable("Cannot queue Garmin activity files")
		}
		return &struct{}{}, nil
	})
}

func (g *garminLinker) queueActivityFiles(ctx context.Context, files []garminActivityPing) error {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, file := range files {
		if !isGarminWalk(file.ActivityType) || (file.FileType != "FIT" && file.FileType != "GPX") {
			continue
		}
		callback := g.cipher.Seal(nil, nil, []byte(file.CallbackURL), []byte("garmin-file:"+file.UserID))
		_, err := tx.ExecContext(ctx, `
			INSERT INTO garmin_activity_jobs (user_id, activity_id, callback)
			SELECT user_id, $2, $3 FROM garmin_links WHERE garmin_user_id = $1
				AND NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = garmin_links.user_id)
			ON CONFLICT (user_id, activity_id) DO UPDATE SET callback = EXCLUDED.callback,
				expires = EXCLUDED.expires, due = LEAST(garmin_activity_jobs.due, EXCLUDED.due)
		`, file.UserID, file.ActivityID, callback)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (store *userExploration) runGarminSync(ctx context.Context, logger *slog.Logger) {
	g := store.garmin
	if g == nil || g.webhookKey == "" {
		return
	}
	// Pace historical requests independently so they leave capacity for daily sync.
	var nextHistory time.Time
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		jobCtx, cancel := context.WithTimeout(ctx, time.Minute)
		if err := store.runGarminActivity(jobCtx, logger); err != nil && ctx.Err() == nil {
			logger.Warn("Garmin activity worker could not advance job")
		}
		cancel()
		jobCtx, cancel = context.WithTimeout(ctx, 30*time.Second)
		if err := g.runGarminBackfill(jobCtx, logger); err != nil && ctx.Err() == nil {
			logger.Warn("Garmin sync worker could not advance job")
		}
		cancel()
		if !time.Now().Before(nextHistory) {
			jobCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := g.runGarminHistory(jobCtx, logger); err != nil && ctx.Err() == nil {
				logger.Warn("Garmin history worker could not advance job")
			}
			cancel()
			nextHistory = time.Now().Add(time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (g *garminLinker) runGarminBackfill(ctx context.Context, logger *slog.Logger) error {
	var user userID
	err := g.db.QueryRowContext(ctx, `
		SELECT user_id FROM garmin_links WHERE sync_due <= now()
		AND NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = garmin_links.user_id)
		ORDER BY sync_due LIMIT 1
	`).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sealed []byte
	var start, end int64
	err = tx.QueryRowContext(ctx, `
		SELECT tokens, sync_through, sync_end FROM garmin_links WHERE user_id = $1 AND sync_due <= now()
		AND NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
	`, user).Scan(&sealed, &start, &end)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if end == 0 {
		end = time.Now().Unix()
	}
	window := int64(garminBackfillWindow / time.Second)
	if start == 0 {
		start = end - window
	}
	// A prolonged downtime can leave more history than one request covers.
	end = min(end, start+window)
	if err := g.requestGarminBackfill(ctx, tx, user, sealed, start, end); err != nil {
		logger.Warn("Garmin activity sync failed", "reason", err.Error())
		_, err = tx.ExecContext(ctx, `
			UPDATE garmin_links SET sync_through = $2, sync_end = $3,
				sync_due = now() + interval '30 minutes' WHERE user_id = $1
		`, user, start, end)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE garmin_links SET sync_through = $2, sync_end = 0,
			history_before = COALESCE(history_before, LEAST($3, $2::bigint - $5::bigint)),
			history_floor = COALESCE(history_floor, $4),
			history_due = CASE WHEN history_before IS NULL THEN now() ELSE history_due END,
			sync_due = CASE WHEN $2::bigint < extract(epoch from now()) - 86400 THEN now()
			ELSE to_timestamp(extract(epoch from now()) +
				mod(86400 + (hashtextextended(user_id, 0) & 2147483647) % 86400
					- (floor(extract(epoch from now()))::bigint + 3600) % 86400, 86400) + 3600) END
		WHERE user_id = $1
	`, user, end, start, garminHistoryFloor(end), window)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	logger.Info("Garmin activity backfill requested")
	return nil
}

// The floor stays fixed while older windows are processed, including across restarts.
func garminHistoryFloor(anchor int64) int64 {
	return time.Unix(anchor, 0).UTC().AddDate(-5, 0, 0).Unix()
}

func (g *garminLinker) runGarminHistory(ctx context.Context, logger *slog.Logger) error {
	var user userID
	err := g.db.QueryRowContext(ctx, `
		SELECT user_id FROM garmin_links
		WHERE (history_due <= now() OR (history_before IS NULL AND sync_through > 0 AND sync_end = 0))
			AND NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = garmin_links.user_id)
		ORDER BY COALESCE(history_due, sync_due), user_id LIMIT 1
	`).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sealed []byte
	var end, floor sql.NullInt64
	var recentThrough int64
	err = tx.QueryRowContext(ctx, `
		SELECT tokens, history_before, history_floor, sync_through FROM garmin_links WHERE user_id = $1
			AND (history_due <= now() OR (history_before IS NULL AND sync_through > 0 AND sync_end = 0))
			AND NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
	`, user).Scan(&sealed, &end, &floor, &recentThrough)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	window := int64(garminBackfillWindow / time.Second)
	before, oldest := end.Int64, floor.Int64
	if !end.Valid {
		// Upgraded connections have already requested at least this recent window.
		before = recentThrough - window
		oldest = garminHistoryFloor(recentThrough)
	}
	start := max(oldest, before-window)
	next := sql.NullTime{}
	if err := g.requestGarminBackfill(ctx, tx, user, sealed, start, before); err != nil {
		logger.Warn("Garmin historical backfill will retry", "reason", err.Error())
		next = sql.NullTime{Time: time.Now().Add(30 * time.Minute), Valid: true}
	} else {
		before = start
		if before > oldest {
			next = sql.NullTime{Time: time.Now().Add(time.Minute), Valid: true}
		}
		logger.Info("Garmin historical backfill requested", "last_window", before == oldest)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE garmin_links SET history_before = $2, history_floor = $3, history_due = $4 WHERE user_id = $1
	`, user, before, oldest, next); err != nil {
		return err
	}
	return tx.Commit()
}

func (g *garminLinker) requestGarminBackfill(ctx context.Context, tx *sql.Tx, user userID, sealed []byte, start, end int64) error {
	data, err := g.cipher.Open(nil, nil, sealed, []byte(user))
	var tokens garminTokens
	if err != nil || json.Unmarshal(data, &tokens) != nil {
		return errors.New("cannot open Garmin credentials")
	}
	if time.Until(tokens.Expires) < time.Minute {
		tokens, err = g.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.Refresh}})
		if err != nil {
			return err
		}
		data, err = json.Marshal(tokens)
		if err != nil {
			return errors.New("cannot encode Garmin credentials")
		}
		sealed = g.cipher.Seal(nil, nil, data, []byte(user))
		if _, err := tx.ExecContext(ctx, "UPDATE garmin_links SET tokens = $2 WHERE user_id = $1", user, sealed); err != nil {
			return errors.New("cannot save refreshed Garmin credentials")
		}
	}
	query := url.Values{
		"summaryStartTimeInSeconds": {strconv.FormatInt(start, 10)},
		"summaryEndTimeInSeconds":   {strconv.FormatInt(end, 10)},
	}
	endpoint := g.backfillURL + "?" + query.Encode()
	err = g.providerRequest(ctx, http.MethodGet, endpoint, tokens.Access, nil, nil)
	if err == garminProviderError(http.StatusConflict) {
		return nil
	}
	if err == garminProviderError(http.StatusUnauthorized) {
		// Force refresh on the next attempt if Garmin expired the token early.
		tokens.Expires = time.Time{}
		data, _ := json.Marshal(tokens)
		sealed := g.cipher.Seal(nil, nil, data, []byte(user))
		if _, updateErr := tx.ExecContext(ctx, "UPDATE garmin_links SET tokens = $2 WHERE user_id = $1", user, sealed); updateErr != nil {
			return errors.New("cannot expire Garmin credentials")
		}
	}
	return err
}

func (store *userExploration) runGarminActivity(ctx context.Context, logger *slog.Logger) error {
	g := store.garmin
	var user userID
	var id int64
	err := g.db.QueryRowContext(ctx, `
		SELECT user_id, activity_id FROM garmin_activity_jobs WHERE due <= now()
		ORDER BY due LIMIT 1
	`).Scan(&user, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sealed []byte
	var garminUser string
	var expired, deleted bool
	err = tx.QueryRowContext(ctx, `
		SELECT j.callback, l.garmin_user_id, j.expires <= now(),
			EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
		FROM garmin_activity_jobs j JOIN garmin_links l USING (user_id)
		WHERE j.user_id = $1 AND j.activity_id = $2 AND j.due <= now()
		FOR UPDATE OF j
	`, user, id).Scan(&sealed, &garminUser, &expired, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var importErr error
	var imported bool
	if !expired && !deleted {
		imported, importErr = store.importGarminActivity(ctx, user, garminUser, id, sealed, tx)
	}
	if importErr != nil {
		logger.Warn("Garmin activity import will retry", "reason", importErr.Error())
		_, err = tx.ExecContext(ctx, `
			UPDATE garmin_activity_jobs SET due = LEAST(expires, now() + interval '5 minutes')
			WHERE user_id = $1 AND activity_id = $2
		`, user, id)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM garmin_activity_jobs WHERE user_id = $1 AND activity_id = $2", user, id)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if imported {
		logger.Info("Garmin activity imported")
	}
	if expired && !deleted {
		logger.Warn("Garmin activity notification expired")
	}
	return nil
}

func (store *userExploration) importGarminActivity(ctx context.Context, user userID, garminUser string, id int64, sealed []byte, tx *sql.Tx) (bool, error) {
	g := store.garmin
	callback, err := g.cipher.Open(nil, nil, sealed, []byte("garmin-file:"+garminUser))
	if err != nil || !validGarminDownload(string(callback)) {
		return false, errors.New("invalid stored Garmin download")
	}
	hash := fmt.Sprintf("garmin:%x", sha256.Sum256(fmt.Appendf(nil, "%s\x00%d", garminUser, id)))
	// The enrollment check and cache load share the same mutex as purgeUser.
	store.mu.Lock()
	var deleted bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)", user).Scan(&deleted)
	if err != nil || deleted {
		store.mu.Unlock()
		return false, err
	}
	state, err := store.loadUser(ctx, user)
	store.mu.Unlock()
	if err != nil {
		return false, errors.New("cannot load exploration state")
	}
	state.mu.RLock()
	_, duplicate := state.hashes[hash]
	state.mu.RUnlock()
	if duplicate {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, string(callback), nil)
	if err != nil {
		return false, errors.New("invalid Garmin download request")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return false, errors.New("cannot download Garmin activity")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, garminProviderError(resp.StatusCode)
	}
	data, err := readGarminBody(resp.Body, maxGPXBytes)
	if err != nil {
		return false, err
	}
	track, err := parseGarminTrack(ctx, data)
	if errors.Is(err, errNoGarminTrack) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record, duplicate := state.reserveImport(hash)
	if duplicate || record.ID == "" {
		return false, nil
	}
	state.finishImport(record, track)
	record, ok := state.getImport(record.ID)
	if !ok || record.Status != "completed" {
		return false, errors.New("cannot persist Garmin activity")
	}
	return true, nil
}
