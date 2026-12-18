package inbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

// Permissions of the liveops inbox and code operator routes and admin commands.
// Built-in admin.RoleSupport grants PermInboxSend; admin.RoleOperator grants "liveops.*".
const (
	// PermInboxSend lets an operator send direct or broadcast inbox messages (including reward attachments).
	PermInboxSend = "liveops.inbox.send"
	// PermCodesDisable lets an operator disable a redeemable code campaign.
	PermCodesDisable = "liveops.codes.disable"
)

const adminBase = admin.RoutePrefix + "liveops"

// AdminRoutes returns the service's operator HTTP routes for the admin listener (admin.ListenOptions.Routes or admin.Server.Handle).
//
//	POST /admin/v1/liveops/inbox/send                  liveops.inbox.send
//	POST /admin/v1/liveops/inbox/broadcast             liveops.inbox.send
//	POST /admin/v1/liveops/codes/campaigns/{id}/disable liveops.codes.disable
func (s *Service) AdminRoutes() []admin.Route {
	return []admin.Route{
		{Method: http.MethodPost, Path: adminBase + "/inbox/send", Permission: PermInboxSend, Handler: s.adminSend},
		{Method: http.MethodPost, Path: adminBase + "/inbox/broadcast", Permission: PermInboxSend, Handler: s.adminBroadcast},
		{Method: http.MethodPost, Path: adminBase + "/codes/campaigns/{id}/disable", Permission: PermCodesDisable, Handler: s.adminDisableCampaign},
	}
}

// RegisterAdminCommands registers the liveops operator commands on r (for GET /admin/v1/commands and POST /admin/v1/run):
//   - "inbox-send" (liveops.inbox.send): inbox-send <account|broadcast[:segment]> <title> <body> [currency:amount|item:id:amount|expires=RFC3339|id=ID ...]
//   - "codes-disable" (liveops.codes.disable): codes-disable <campaign-id> [reason...]
func (s *Service) RegisterAdminCommands(r *admin.Registry) error {
	if r == nil {
		return errors.New("inbox: nil admin registry")
	}
	if err := r.Register(
		"inbox-send",
		"inbox-send <account|broadcast[:segment]> <title> <body> [currency:amount|item:id:amount|expires=RFC3339|id=ID ...] - send a player or broadcast inbox message",
		PermInboxSend,
		s.cmdInboxSend,
	); err != nil {
		return err
	}
	return r.Register(
		"codes-disable",
		"codes-disable <campaign-id> [reason...] - disable a redeemable code campaign",
		PermCodesDisable,
		s.cmdCodesDisable,
	)
}

func (s *Service) cmdInboxSend(ctx context.Context, args []string) (string, error) {
	if len(args) < 3 {
		return "", errors.New("usage: inbox-send <account|broadcast[:segment]> <title> <body> [currency:amount|item:id:amount|expires=RFC3339|id=ID ...]")
	}
	target, title, body := args[0], args[1], args[2]
	var (
		id      string
		expires *time.Time
		att     Attachment
	)
	for _, tok := range args[3:] {
		switch {
		case strings.HasPrefix(tok, "id="):
			id = strings.TrimPrefix(tok, "id=")
		case strings.HasPrefix(tok, "expires="):
			t, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(tok, "expires="))
			if err != nil {
				return "", fmt.Errorf("invalid expires timestamp %q: %w", tok, err)
			}
			u := t.UTC()
			expires = &u
		case strings.HasPrefix(tok, "item:"):
			rest := strings.TrimPrefix(tok, "item:")
			itemID, amtStr, ok := strings.Cut(rest, ":")
			amt, err := strconv.ParseInt(amtStr, 10, 64)
			if !ok || err != nil || amt <= 0 {
				return "", fmt.Errorf("invalid item attachment %q (want item:<id>:<amount>)", tok)
			}
			att.Items = append(att.Items, economy.Amount{ID: itemID, Amount: amt})
		default:
			curID, amtStr, ok := strings.Cut(tok, ":")
			amt, err := strconv.ParseInt(amtStr, 10, 64)
			if !ok || err != nil || amt <= 0 {
				return "", fmt.Errorf("invalid attachment %q (want <currency>:<amount>, item:<id>:<amount>, expires=<RFC3339> or id=<id>)", tok)
			}
			att.Currencies = append(att.Currencies, economy.Amount{ID: curID, Amount: amt})
		}
	}
	var attPtr *Attachment
	if len(att.Currencies) > 0 || len(att.Items) > 0 {
		attPtr = &att
	}
	if target == "broadcast" || strings.HasPrefix(target, "broadcast:") {
		seg := strings.TrimPrefix(target, "broadcast")
		seg = strings.TrimPrefix(seg, ":")
		msg, err := s.Broadcast(ctx, BroadcastRequest{
			ID:         id,
			Segment:    seg,
			Title:      title,
			Body:       body,
			Attachment: attPtr,
			Expires:    expires,
			Actor:      "admin",
		})
		if err != nil {
			return "", err
		}
		if seg != "" {
			return fmt.Sprintf("sent broadcast %s to segment %s", msg.ID, seg), nil
		}
		return fmt.Sprintf("sent broadcast %s to all accounts", msg.ID), nil
	}
	msg, err := s.SendMessage(ctx, SendMessageRequest{
		ID:         id,
		Account:    target,
		Title:      title,
		Body:       body,
		Attachment: attPtr,
		Expires:    expires,
		Actor:      "admin",
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sent message %s to %s", msg.ID, msg.Account), nil
}

func (s *Service) cmdCodesDisable(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("usage: codes-disable <campaign-id> [reason...]")
	}
	campaignID := args[0]
	reason := strings.TrimSpace(strings.Join(args[1:], " "))
	if err := s.DisableCampaign(ctx, campaignID, "admin", reason); err != nil {
		return "", err
	}
	return fmt.Sprintf("disabled campaign %s", campaignID), nil
}

func (s *Service) adminSend(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	var req sendMessageHTTPRequest
	if !decodeStrictJSON(w, r, &req) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	exp, ok := parseOptionalTime(req.Expires)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = r.Header.Get(admin.ReasonHeader)
	}
	c.SetSubject("account:" + req.Account)
	if reason != "" {
		c.Set("reason", reason)
	}
	msg, err := s.SendMessage(r.Context(), SendMessageRequest{
		ID:         req.ID,
		Account:    req.Account,
		TitleKey:   req.TitleKey,
		BodyKey:    req.BodyKey,
		Title:      req.Title,
		Body:       req.Body,
		Attachment: req.Attachment,
		Expires:    exp,
		Actor:      c.Principal.Actor(),
		Reason:     reason,
	})
	if err != nil {
		writeHTTPError(w, err, false)
		return
	}
	c.Set("messageId", msg.ID)
	writeJSON(w, http.StatusOK, messageResponseFrom(msg))
}

func (s *Service) adminBroadcast(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	var req broadcastHTTPRequest
	if !decodeStrictJSON(w, r, &req) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	exp, ok := parseOptionalTime(req.Expires)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = r.Header.Get(admin.ReasonHeader)
	}
	if req.Segment != "" {
		c.SetSubject("segment:" + req.Segment)
	} else {
		c.SetSubject("broadcast:all")
	}
	if reason != "" {
		c.Set("reason", reason)
	}
	msg, err := s.Broadcast(r.Context(), BroadcastRequest{
		ID:         req.ID,
		Segment:    req.Segment,
		TitleKey:   req.TitleKey,
		BodyKey:    req.BodyKey,
		Title:      req.Title,
		Body:       req.Body,
		Attachment: req.Attachment,
		Expires:    exp,
		Actor:      c.Principal.Actor(),
		Reason:     reason,
	})
	if err != nil {
		writeHTTPError(w, err, false)
		return
	}
	c.Set("messageId", msg.ID)
	writeJSON(w, http.StatusOK, messageResponseFrom(msg))
}

type disableCampaignRequest struct {
	Reason string `json:"reason,omitempty"`
}

func (s *Service) adminDisableCampaign(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	campaignID := r.PathValue("id")
	c.SetSubject("campaign:" + campaignID)
	var req disableCampaignRequest
	if r.Body != nil && r.ContentLength != 0 {
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
	}
	reason := req.Reason
	if reason == "" {
		reason = r.Header.Get(admin.ReasonHeader)
	}
	if reason != "" {
		c.Set("reason", reason)
	}
	if err := s.DisableCampaign(r.Context(), campaignID, c.Principal.Actor(), reason); err != nil {
		writeHTTPError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaignId": campaignID, "disabled": true})
}
