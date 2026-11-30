package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

type sharingInvite struct {
	ID, Digest, Mode, ActivityID, SenderName, RecipientName, Status string
	Sender, Recipient                                               userID
	ExpiresAt                                                       time.Time
}

type sharingWindow struct {
	Start time.Time
	End   time.Time
}

type sharingConnection struct {
	ID, SenderName, RecipientName string
	Sender, Recipient             userID
	Approved                      bool
	Windows                       []sharingWindow
}

type walkShare struct {
	ID           string    `json:"shareId" format:"uuid"`
	ActivityID   string    `json:"activityId" format:"uuid"`
	ConnectionID string    `json:"connectionId" format:"uuid"`
	CreatedAt    time.Time `json:"createdAt"`
}

type historyShare struct {
	ID           string    `json:"historyShareId" format:"uuid"`
	Status       string    `json:"status" enum:"completed"`
	CutoffAt     time.Time `json:"cutoffAt"`
	Eligible     int       `json:"eligibleWalkCount"`
	Added        int       `json:"newlySharedWalkCount"`
	ConnectionID string    `json:"connectionId" format:"uuid"`
}

// Automatic shares are derived from immutable activity import times and saved
// rule windows. A completed import and its sharing eligibility survive together.
type sharingData struct {
	Invites     map[string]sharingInvite
	Connections map[string]sharingConnection
	Shares      map[string]walkShare
	Revoked     map[string]string // share ID to connection ID
	History     map[string]historyShare
}

type walkSharing struct {
	mu   sync.Mutex
	db   *sql.DB
	data sharingData
}

func newWalkSharing() *walkSharing {
	return &walkSharing{data: sharingData{
		Invites: map[string]sharingInvite{}, Connections: map[string]sharingConnection{},
		Shares: map[string]walkShare{}, Revoked: map[string]string{}, History: map[string]historyShare{},
	}}
}

func (sharing *walkSharing) open(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS walk_sharing (
		id boolean PRIMARY KEY CHECK (id), snapshot jsonb NOT NULL
	)`); err != nil {
		return err
	}
	var data []byte
	err := db.QueryRowContext(ctx, "SELECT snapshot FROM walk_sharing WHERE id").Scan(&data)
	if err == nil {
		err = json.Unmarshal(data, &sharing.data)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	sharing.db = db
	return err
}

func (sharing *walkSharing) change(ctx context.Context, fn func(*sharingData) error) error {
	sharing.mu.Lock()
	defer sharing.mu.Unlock()
	next := sharingData{maps.Clone(sharing.data.Invites), maps.Clone(sharing.data.Connections),
		maps.Clone(sharing.data.Shares), maps.Clone(sharing.data.Revoked), maps.Clone(sharing.data.History)}
	if err := fn(&next); err != nil {
		return err
	}
	if sharing.db != nil {
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if _, err := sharing.db.ExecContext(ctx, `INSERT INTO walk_sharing VALUES (true, $1::jsonb)
			ON CONFLICT (id) DO UPDATE SET snapshot = EXCLUDED.snapshot`, string(data)); err != nil {
			return err
		}
	}
	sharing.data = next
	return nil
}

func sharingUUID(raw []byte) string {
	raw[6] = raw[6]&15 | 64
	raw[8] = raw[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

func newSharingID() string {
	var raw [16]byte
	rand.Read(raw[:])
	return sharingUUID(raw[:])
}

func inviteDigest(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func shareFor(connection sharingConnection, record importRecord) walkShare {
	hash := sha256.Sum256([]byte(connection.ID + record.ID))
	return walkShare{sharingUUID(hash[:]), record.ID, connection.ID, record.CreatedAt}
}

func (connection sharingConnection) enabled() bool {
	return len(connection.Windows) != 0 && connection.Windows[len(connection.Windows)-1].End.IsZero()
}

func (connection *sharingConnection) toggle(enabled bool, now time.Time) {
	if enabled == connection.enabled() {
		return
	}
	connection.Windows = slices.Clone(connection.Windows)
	if enabled {
		connection.Windows = append(connection.Windows, sharingWindow{Start: now})
	} else {
		connection.Windows[len(connection.Windows)-1].End = now
	}
}

func (connection sharingConnection) automatic(record importRecord) bool {
	if record.KeepPrivate {
		return false
	}
	for _, window := range connection.Windows {
		if !record.CreatedAt.Before(window.Start) && (window.End.IsZero() || record.CreatedAt.Before(window.End)) {
			return true
		}
	}
	return false
}

func (data *sharingData) connection(invite sharingInvite) sharingConnection {
	for _, existing := range data.Connections {
		if existing.Sender == invite.Sender && existing.Recipient == invite.Recipient {
			existing.SenderName, existing.RecipientName = invite.SenderName, invite.RecipientName
			return existing
		}
	}
	return sharingConnection{ID: newSharingID(), Sender: invite.Sender, Recipient: invite.Recipient,
		SenderName: invite.SenderName, RecipientName: invite.RecipientName}
}

func (data *sharingData) activeShare(connection sharingConnection, record importRecord) bool {
	share := shareFor(connection, record)
	_, explicit := data.Shares[share.ID]
	return data.Revoked[share.ID] == "" && (explicit || connection.automatic(record))
}

func (store *userExploration) sharingActivities(owner userID) (map[string]importRecord, error) {
	return store.sharingActivitySnapshot(owner, false)
}

func (store *userExploration) sharingActivitySnapshot(owner userID, includePending bool) (map[string]importRecord, error) {
	state, err := store.forUser(owner)
	if err != nil {
		return nil, err
	}
	state.mu.RLock()
	defer state.mu.RUnlock()
	records := maps.Clone(state.Imports)
	if includePending {
		for id, record := range state.pending {
			if record.Status != "failed" {
				records[id] = record
			}
		}
	}
	return records, nil
}

func (store *userExploration) sharedWalks(ctx context.Context, data *sharingData, user userID, received bool, visit func(sharingConnection, importRecord, walkShare)) error {
	for _, connection := range data.Connections {
		if (received && connection.Recipient != user) || (!received && connection.Sender != user) {
			continue
		}
		other := connection.Recipient
		if received {
			other = connection.Sender
		}
		if err := store.checkEnrollment(ctx, other); err != nil {
			if err.GetStatus() == 403 {
				continue
			}
			return err
		}
		records, err := store.sharingActivities(connection.Sender)
		if err != nil {
			return err
		}
		for _, record := range records {
			if record.Status == "completed" && data.activeShare(connection, record) {
				share := shareFor(connection, record)
				if explicit, ok := data.Shares[share.ID]; ok {
					share = explicit
				}
				visit(connection, record, share)
			}
		}
	}
	return nil
}

func (store *userExploration) sharedCoverage(ctx context.Context, user userID) (map[string][]interval, error) {
	sharing := store.sharing
	sharing.mu.Lock()
	defer sharing.mu.Unlock()
	coverage := make(map[string][]interval)
	err := store.sharedWalks(ctx, &sharing.data, user, true, func(_ sharingConnection, record importRecord, _ walkShare) {
		for id, intervals := range record.Matches {
			coverage[id] = append(coverage[id], intervals...)
		}
	})
	return coverage, err
}

func combinedCoverage(personal, shared map[string][]interval) map[string][]interval {
	if len(shared) == 0 {
		return personal
	}
	combined := maps.Clone(personal)
	for id, intervals := range shared {
		combined[id] = mergeCoverage(append(intervals, personal[id]...))
	}
	return combined
}

func (sharing *walkSharing) purge(ctx context.Context, user userID) error {
	return sharing.change(ctx, func(data *sharingData) error {
		maps.DeleteFunc(data.Invites, func(_ string, invite sharingInvite) bool {
			return invite.Sender == user || invite.Recipient == user
		})
		maps.DeleteFunc(data.Connections, func(_ string, connection sharingConnection) bool {
			return connection.Sender == user || connection.Recipient == user
		})
		data.removeOrphanedShares()
		return nil
	})
}

func (data *sharingData) shareHistory(connection sharingConnection, records map[string]importRecord, now time.Time) historyShare {
	history := historyShare{ID: newSharingID(), Status: "completed", CutoffAt: now, ConnectionID: connection.ID}
	for _, record := range records {
		if record.KeepPrivate || !record.CreatedAt.Before(now) {
			continue
		}
		history.Eligible++
		share := shareFor(connection, record)
		if data.activeShare(connection, record) || data.Revoked[share.ID] != "" {
			continue
		}
		share.CreatedAt = now
		data.Shares[share.ID] = share
		history.Added++
	}
	data.History[history.ID] = history
	return history
}

func (data *sharingData) removeOrphanedShares() {
	maps.DeleteFunc(data.Shares, func(_ string, share walkShare) bool {
		return data.Connections[share.ConnectionID].ID == ""
	})
	maps.DeleteFunc(data.Revoked, func(_, connectionID string) bool {
		return data.Connections[connectionID].ID == ""
	})
	maps.DeleteFunc(data.History, func(_ string, history historyShare) bool {
		return data.Connections[history.ConnectionID].ID == ""
	})
}
