package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type sharingResponse[T any] struct{ Body T }
type sharingPage[T any] struct {
	Items      []T    `json:"items" nullable:"false"`
	NextCursor string `json:"nextCursor,omitempty" format:"uuid"`
}
type WalkSharingPageInput struct {
	Cursor string `query:"cursor" format:"uuid"`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100"`
}
type inviteCreateInput struct {
	Body struct {
		Mode        string `json:"mode" enum:"single_walk,past_walks,future_walks,past_and_future_walks"`
		ActivityID  string `json:"activityId,omitempty" format:"uuid"`
		DisplayName string `json:"displayName,omitempty" deprecated:"true" minLength:"1" maxLength:"80" pattern:"\\S" doc:"Deprecated. The server uses the verified Google name."`
	}
}
type WalkInviteToken struct {
	Token string `json:"token" minLength:"64" maxLength:"64" pattern:"^[a-f0-9]{64}$"`
}
type invitePreviewInput struct{ Body WalkInviteToken }
type inviteAcceptInput struct {
	Body struct {
		WalkInviteToken
		DisplayName string `json:"displayName,omitempty" deprecated:"true" minLength:"1" maxLength:"80" pattern:"\\S" doc:"Deprecated. The server uses the verified Google name."`
	}
}
type invitePath struct {
	ID string `path:"inviteId" format:"uuid"`
}
type sharePath struct {
	ID string `path:"shareId" format:"uuid"`
}
type historyPath struct {
	ID string `path:"historyShareId" format:"uuid"`
}
type WalkSharingConnectionPath struct {
	ID string `path:"connectionId" format:"uuid"`
}
type shareCreateInput struct {
	Body struct {
		ActivityID   string `json:"activityId" format:"uuid"`
		ConnectionID string `json:"connectionId" format:"uuid"`
	}
}
type historyCreateInput struct {
	Body struct {
		ConnectionID string `json:"connectionId" format:"uuid"`
	}
}
type shareListInput struct {
	WalkSharingPageInput
	Direction string `query:"direction" required:"true" enum:"sent,received"`
}
type autoShareInput struct {
	WalkSharingConnectionPath
	Body struct {
		Enabled bool `json:"enabled"`
	}
}
type inviteView struct {
	ID            string    `json:"inviteId" format:"uuid"`
	Mode          string    `json:"mode" enum:"single_walk,past_walks,future_walks,past_and_future_walks"`
	Status        string    `json:"status" enum:"open,pending_confirmation,accepted"`
	SenderName    string    `json:"senderDisplayName"`
	RecipientName string    `json:"recipientDisplayName,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt"`
}
type inviteCreated struct {
	ID        string    `json:"inviteId" format:"uuid"`
	URL       string    `json:"inviteUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type sharingConfirmation struct {
	ConnectionID    string `json:"connectionId" format:"uuid"`
	HistoryShareID  string `json:"historyShareId,omitempty" format:"uuid"`
	AutoShareRuleID string `json:"autoShareRuleId,omitempty" format:"uuid"`
}
type connectionView struct {
	ID                string `json:"connectionId" format:"uuid"`
	DisplayName       string `json:"displayName"`
	Direction         string `json:"direction" enum:"sent,received"`
	AutoShareEnabled  bool   `json:"autoShareEnabled"`
	AutoShareApproved bool   `json:"autoShareApproved"`
}
type shareView struct {
	walkShare
	DisplayName       string    `json:"displayName"`
	ActivityCreatedAt time.Time `json:"activityCreatedAt"`
}
type autoShareView struct {
	Enabled   bool       `json:"enabled"`
	EnabledAt *time.Time `json:"enabledAt,omitempty"`
}

func (invite sharingInvite) view() inviteView {
	return inviteView{invite.ID, invite.Mode, invite.Status, invite.SenderName, invite.RecipientName, invite.ExpiresAt}
}

func sharingNameRequired() error {
	return huma.Error409Conflict("Sign out and sign back in with a Google account that has a display name to use walk invites.")
}

func sharingNotFound() error { return huma.Error404NotFound("Walk sharing resource not found") }

func sharingResult[T any](value T, err error) (*sharingResponse[T], error) {
	if err == nil {
		return &sharingResponse[T]{Body: value}, nil
	}
	var status huma.StatusError
	if errors.As(err, &status) {
		return nil, status
	}
	return nil, huma.Error500InternalServerError("Cannot access walk sharing")
}

func sharingPageOf[T any](items []T, input WalkSharingPageInput, id func(T) string) sharingPage[T] {
	slices.SortFunc(items, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	start, _ := slices.BinarySearchFunc(items, input.Cursor, func(item T, cursor string) int {
		return strings.Compare(id(item), cursor)
	})
	if start < len(items) && id(items[start]) == input.Cursor {
		start++
	}
	end := min(start+input.Limit, len(items))
	page := sharingPage[T]{Items: items[start:end]}
	if end < len(items) {
		page.NextCursor = id(items[end-1])
	}
	return page
}

func sharingUser(ctx context.Context) userID {
	return ctx.Value(authenticatedUserKey{}).(userID)
}

func (store *userExploration) changeSharing(ctx context.Context, fn func(*sharingData) error) error {
	return store.sharing.change(ctx, func(data *sharingData) error {
		if err := store.checkEnrollment(ctx, sharingUser(ctx)); err != nil {
			return err
		}
		return fn(data)
	})
}

func (store *userExploration) eligibleInvite(ctx context.Context, data *sharingData, token string) (sharingInvite, error) {
	invite := data.Invites[inviteDigest(token)]
	if invite.ID == "" || invite.Status != "open" || !time.Now().Before(invite.ExpiresAt) || invite.Sender == sharingUser(ctx) {
		return sharingInvite{}, sharingNotFound()
	}
	if err := store.checkEnrollment(ctx, invite.Sender); err != nil {
		return sharingInvite{}, err
	}
	return invite, nil
}

func registerWalkSharing(api huma.API, store *userExploration, secure func(huma.Operation) huma.Operation) {
	op := func(id, method, path string, status int, description string) huma.Operation {
		operation := secure(huma.Operation{OperationID: id, Method: method, Path: "/api/v1/walk-sharing" + path,
			DefaultStatus: status, Tags: []string{"walk-sharing"}, Description: description,
			Errors: []int{http.StatusNotFound, http.StatusInternalServerError}})
		operation.Middlewares = append(operation.Middlewares, func(ctx huma.Context, next func(huma.Context)) {
			ctx.SetHeader("Cache-Control", "private, no-store")
			next(ctx)
		})
		return operation
	}
	create := op("create-walk-sharing-invite", "POST", "/invites", 201, "Activity ID is required only for single_walk. Only the owner can share a completed activity. The sender name comes from their verified Google identity.")
	create.Errors = append(create.Errors, 409)
	huma.Register(api, create, func(ctx context.Context, in *inviteCreateInput) (*sharingResponse[inviteCreated], error) {
		if (in.Body.Mode == "single_walk") != (in.Body.ActivityID != "") {
			return nil, huma.Error422UnprocessableEntity("Activity ID is required only for a single walk",
				&huma.ErrorDetail{Location: "body.activityId", Message: "Provide an activity ID for single_walk only."})
		}
		identity := identityFromContext(ctx)
		if identity.DisplayName == "" {
			return nil, sharingNameRequired()
		}
		owner := identity.User
		if in.Body.ActivityID != "" {
			records, err := store.sharingActivities(owner)
			if err != nil || records[in.Body.ActivityID].Status != "completed" {
				if err == nil {
					err = sharingNotFound()
				}
				return sharingResult(inviteCreated{}, err)
			}
		}
		token := hex.EncodeToString(randBytes())
		now := time.Now().UTC()
		invite := sharingInvite{ID: newSharingID(), Digest: inviteDigest(token), Mode: in.Body.Mode, ActivityID: in.Body.ActivityID,
			Sender: owner, SenderName: identity.DisplayName, Status: "open", ExpiresAt: now.Add(7 * 24 * time.Hour)}
		err := store.changeSharing(ctx, func(data *sharingData) error {
			for digest, existing := range data.Invites {
				if !now.Before(existing.ExpiresAt) {
					delete(data.Invites, digest)
				}
			}
			data.Invites[invite.Digest] = invite
			return nil
		})
		return sharingResult(inviteCreated{invite.ID, "/#walk-invite=" + token, invite.ExpiresAt}, err)
	})
	huma.Register(api, op("preview-walk-sharing-invite", "POST", "/invites/preview", 200, "Preview an open invite without claiming it."), func(ctx context.Context, in *invitePreviewInput) (*sharingResponse[inviteView], error) {
		store.sharing.mu.Lock()
		defer store.sharing.mu.Unlock()
		invite, err := store.eligibleInvite(ctx, &store.sharing.data, in.Body.Token)
		return sharingResult(invite.view(), err)
	})
	accept := op("accept-walk-sharing-invite", "POST", "/invites/accept", 200, "An explicit, signed-in claim consumes the token. The recipient name comes from their verified Google identity. History and future scopes require sender confirmation.")
	accept.Errors = append(accept.Errors, 409)
	huma.Register(api, accept, func(ctx context.Context, in *inviteAcceptInput) (*sharingResponse[inviteView], error) {
		identity := identityFromContext(ctx)
		if identity.DisplayName == "" {
			return nil, sharingNameRequired()
		}
		var result inviteView
		err := store.changeSharing(ctx, func(data *sharingData) error {
			invite, err := store.eligibleInvite(ctx, data, in.Body.Token)
			if err != nil {
				return err
			}
			invite.Recipient, invite.RecipientName = identity.User, identity.DisplayName
			invite.Status = "pending_confirmation"
			if invite.Mode == "single_walk" {
				connection := data.connection(invite)
				data.Connections[connection.ID] = connection
				records, err := store.sharingActivities(invite.Sender)
				if err != nil {
					return err
				}
				record := records[invite.ActivityID]
				if record.Status != "completed" {
					return sharingNotFound()
				}
				if data.Revoked[shareFor(connection, record).ID] != "" {
					return huma.Error409Conflict("This walk share was removed")
				}
				data.addShare(connection, record, time.Now().UTC())
				invite.Status = "accepted"
			}
			data.Invites[invite.Digest] = invite
			result = invite.view()
			return nil
		})
		return sharingResult(result, err)
	})
	huma.Register(api, op("list-walk-sharing-invites", "GET", "/invites", 200, "List your unexpired outgoing invites."), func(ctx context.Context, in *WalkSharingPageInput) (*sharingResponse[sharingPage[inviteView]], error) {
		store.sharing.mu.Lock()
		defer store.sharing.mu.Unlock()
		items := []inviteView{}
		for _, invite := range store.sharing.data.Invites {
			if invite.Sender == sharingUser(ctx) && time.Now().Before(invite.ExpiresAt) {
				items = append(items, invite.view())
			}
		}
		return sharingResult(sharingPageOf(items, *in, func(item inviteView) string { return item.ID }), nil)
	})
	huma.Register(api, op("confirm-walk-sharing-invite", "POST", "/invites/{inviteId}/confirm", 200, "Confirm the accepting account. History is applied atomically and future sharing starts at the same cutoff."), func(ctx context.Context, in *invitePath) (*sharingResponse[sharingConfirmation], error) {
		var result sharingConfirmation
		err := store.changeSharing(ctx, func(data *sharingData) error {
			invite, ok := data.outgoingInvite(sharingUser(ctx), in.ID)
			if !ok || invite.Status != "pending_confirmation" {
				return sharingNotFound()
			}
			if err := store.checkEnrollment(ctx, invite.Recipient); err != nil {
				return err
			}
			now := time.Now().UTC()
			connection := data.connection(invite)
			result.ConnectionID = connection.ID
			if invite.Mode == "past_walks" || invite.Mode == "past_and_future_walks" {
				records, err := store.sharingActivitySnapshot(invite.Sender, true)
				if err != nil {
					return err
				}
				result.HistoryShareID = data.shareHistory(connection, records, now).ID
			}
			if invite.Mode == "future_walks" || invite.Mode == "past_and_future_walks" {
				connection.Approved = true
				connection.toggle(true, now)
				result.AutoShareRuleID = connection.ID
			}
			data.Connections[connection.ID] = connection
			invite.Status = "accepted"
			data.Invites[invite.Digest] = invite
			return nil
		})
		return sharingResult(result, err)
	})
	huma.Register(api, op("cancel-walk-sharing-invite", "DELETE", "/invites/{inviteId}", 204, "Cancel an open invite or an invite awaiting confirmation."), func(ctx context.Context, in *invitePath) (*struct{}, error) {
		err := store.changeSharing(ctx, func(data *sharingData) error {
			invite, ok := data.outgoingInvite(sharingUser(ctx), in.ID)
			if !ok || invite.Status == "accepted" {
				return sharingNotFound()
			}
			delete(data.Invites, invite.Digest)
			return nil
		})
		return sharingEmpty(err)
	})
	registerSharingConnections(api, store, op)
}

func randBytes() []byte {
	var bytes [32]byte
	rand.Read(bytes[:])
	return bytes[:]
}

func (data *sharingData) outgoingInvite(user userID, id string) (sharingInvite, bool) {
	for _, invite := range data.Invites {
		if invite.ID == id && invite.Sender == user && time.Now().Before(invite.ExpiresAt) {
			return invite, true
		}
	}
	return sharingInvite{}, false
}

func (data *sharingData) addShare(connection sharingConnection, record importRecord, now time.Time) walkShare {
	share := shareFor(connection, record)
	if existing, ok := data.Shares[share.ID]; ok {
		return existing
	}
	if connection.automatic(record) {
		return share
	}
	share.CreatedAt = now
	data.Shares[share.ID] = share
	return share
}

func sharingEmpty(err error) (*struct{}, error) {
	_, err = sharingResult(struct{}{}, err)
	return nil, err
}

func registerSharingConnections(api huma.API, store *userExploration, op func(string, string, string, int, string) huma.Operation) {
	huma.Register(api, op("list-walk-sharing-connections", "GET", "/connections", 200, "List only connections linked to the signed-in account."), func(ctx context.Context, in *WalkSharingPageInput) (*sharingResponse[sharingPage[connectionView]], error) {
		store.sharing.mu.Lock()
		defer store.sharing.mu.Unlock()
		items := []connectionView{}
		for _, connection := range store.sharing.data.Connections {
			switch sharingUser(ctx) {
			case connection.Sender:
				items = append(items, connectionView{connection.ID, connection.RecipientName, "sent", connection.enabled(), connection.Approved})
			case connection.Recipient:
				items = append(items, connectionView{connection.ID, connection.SenderName, "received", connection.enabled(), connection.Approved})
			}
		}
		return sharingResult(sharingPageOf(items, *in, func(item connectionView) string { return item.ID }), nil)
	})
	huma.Register(api, op("stop-sharing-with-recipient", "DELETE", "/connections/{connectionId}", 204, "Remove your outgoing connection and revoke its past and future walk sharing."), func(ctx context.Context, in *WalkSharingConnectionPath) (*struct{}, error) {
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection := data.Connections[in.ID]
			if connection.Sender != sharingUser(ctx) {
				return sharingNotFound()
			}
			delete(data.Connections, in.ID)
			maps.DeleteFunc(data.Invites, func(_ string, invite sharingInvite) bool {
				return invite.Sender == connection.Sender && invite.Recipient == connection.Recipient
			})
			data.removeOrphanedShares()
			return nil
		})
		return sharingEmpty(err)
	})
	createShare := op("create-walk-share", "POST", "/shares", 201, "Share one completed activity with an existing outgoing connection. Removing a share prevents re-sharing the same activity to that connection.")
	createShare.Errors = append(createShare.Errors, 409)
	huma.Register(api, createShare, func(ctx context.Context, in *shareCreateInput) (*sharingResponse[walkShare], error) {
		var result walkShare
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection, err := store.outgoingConnection(ctx, data, in.Body.ConnectionID)
			if err != nil {
				return err
			}
			records, err := store.sharingActivities(connection.Sender)
			if err != nil {
				return err
			}
			record := records[in.Body.ActivityID]
			if record.Status != "completed" {
				return sharingNotFound()
			}
			if data.Revoked[shareFor(connection, record).ID] != "" {
				return huma.Error409Conflict("This walk share was removed")
			}
			result = data.addShare(connection, record, time.Now().UTC())
			return nil
		})
		return sharingResult(result, err)
	})
	huma.Register(api, op("list-walk-shares", "GET", "/shares", 200, "List shares sent or received by the signed-in account."), func(ctx context.Context, in *shareListInput) (*sharingResponse[sharingPage[shareView]], error) {
		store.sharing.mu.Lock()
		defer store.sharing.mu.Unlock()
		items := []shareView{}
		received := in.Direction == "received"
		err := store.sharedWalks(ctx, &store.sharing.data, sharingUser(ctx), received, func(connection sharingConnection, record importRecord, share walkShare) {
			name := connection.RecipientName
			if received {
				name = connection.SenderName
			}
			items = append(items, shareView{share, name, record.CreatedAt})
		})
		return sharingResult(sharingPageOf(items, in.WalkSharingPageInput, func(item shareView) string { return item.ID }), err)
	})
	huma.Register(api, op("delete-walk-share", "DELETE", "/shares/{shareId}", 204, "Remove this activity's contribution. Either party can remove it."), func(ctx context.Context, in *sharePath) (*struct{}, error) {
		user := sharingUser(ctx)
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection := data.Connections[data.Revoked[in.ID]]
			if connection.Sender == user || connection.Recipient == user {
				return nil
			}
			var connectionID string
			for _, received := range []bool{false, true} {
				if err := store.sharedWalks(ctx, data, user, received, func(connection sharingConnection, _ importRecord, share walkShare) {
					if share.ID == in.ID {
						connectionID = connection.ID
					}
				}); err != nil {
					return err
				}
			}
			if connectionID == "" {
				return sharingNotFound()
			}
			data.Revoked[in.ID] = connectionID
			delete(data.Shares, in.ID)
			return nil
		})
		return sharingEmpty(err)
	})
	auto := op("set-walk-auto-sharing", "PUT", "/connections/{connectionId}/auto-share", 200, "Toggle an approved outgoing rule. Disabling preserves past shares.")
	auto.Errors = append(auto.Errors, 409)
	huma.Register(api, auto, func(ctx context.Context, in *autoShareInput) (*sharingResponse[autoShareView], error) {
		var result autoShareView
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection, err := store.outgoingConnection(ctx, data, in.ID)
			if err != nil {
				return err
			}
			if in.Body.Enabled && !connection.Approved {
				return huma.Error409Conflict("Send a future-walk invite to get approval")
			}
			connection.toggle(in.Body.Enabled, time.Now().UTC())
			data.Connections[in.ID] = connection
			result.Enabled = connection.enabled()
			if result.Enabled {
				result.EnabledAt = &connection.Windows[len(connection.Windows)-1].Start
			}
			return nil
		})
		return sharingResult(result, err)
	})
	huma.Register(api, op("withdraw-walk-auto-sharing", "DELETE", "/connections/{connectionId}/auto-share", 204, "Withdraw approval for an incoming rule. The sender must obtain approval again before enabling it."), func(ctx context.Context, in *WalkSharingConnectionPath) (*struct{}, error) {
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection := data.Connections[in.ID]
			if connection.Recipient != sharingUser(ctx) {
				return sharingNotFound()
			}
			connection.toggle(false, time.Now().UTC())
			connection.Approved = false
			data.Connections[in.ID] = connection
			for digest, invite := range data.Invites {
				if invite.Sender == connection.Sender && invite.Recipient == connection.Recipient &&
					invite.Status == "pending_confirmation" && (invite.Mode == "future_walks" || invite.Mode == "past_and_future_walks") {
					delete(data.Invites, digest)
				}
			}
			return nil
		})
		return sharingEmpty(err)
	})
	huma.Register(api, op("create-walk-history-share", "POST", "/history-shares", 202, "Share eligible walks already imported with an existing outgoing connection. Private walks are skipped. Walks still matching contribute only after successful completion."), func(ctx context.Context, in *historyCreateInput) (*sharingResponse[historyShare], error) {
		var result historyShare
		err := store.changeSharing(ctx, func(data *sharingData) error {
			connection, err := store.outgoingConnection(ctx, data, in.Body.ConnectionID)
			if err != nil {
				return err
			}
			now := time.Now().UTC()
			records, err := store.sharingActivitySnapshot(connection.Sender, true)
			if err != nil {
				return err
			}
			result = data.shareHistory(connection, records, now)
			return nil
		})
		return sharingResult(result, err)
	})
	huma.Register(api, op("get-walk-history-share", "GET", "/history-shares/{historyShareId}", 200, "Get the result of your one-time history share."), func(ctx context.Context, in *historyPath) (*sharingResponse[historyShare], error) {
		store.sharing.mu.Lock()
		defer store.sharing.mu.Unlock()
		history := store.sharing.data.History[in.ID]
		if store.sharing.data.Connections[history.ConnectionID].Sender != sharingUser(ctx) {
			return sharingResult(historyShare{}, sharingNotFound())
		}
		return sharingResult(history, nil)
	})
	huma.Register(api, op("preview-walk-history-share", "GET", "/history-shares/preview", 200, "Count non-private walks currently eligible for a history share, including imports still matching."), func(ctx context.Context, _ *struct{}) (*sharingResponse[struct {
		Eligible int `json:"eligibleWalkCount" minimum:"0"`
	}], error) {
		result := struct {
			Eligible int `json:"eligibleWalkCount" minimum:"0"`
		}{}
		records, err := store.sharingActivitySnapshot(sharingUser(ctx), true)
		for _, record := range records {
			if !record.KeepPrivate {
				result.Eligible++
			}
		}
		return sharingResult(result, err)
	})
}

func (store *userExploration) outgoingConnection(ctx context.Context, data *sharingData, id string) (sharingConnection, error) {
	connection := data.Connections[id]
	if connection.Sender != sharingUser(ctx) {
		return sharingConnection{}, sharingNotFound()
	}
	return connection, store.checkEnrollment(ctx, connection.Recipient)
}
