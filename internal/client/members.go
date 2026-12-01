package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"jove.run/jove/internal/api"
)

func groupPath(group string) string { return "/v1/groups/" + url.PathEscape(group) }

func (c *Client) GroupMembers(ctx context.Context, group string) ([]api.Member, error) {
	var members []api.Member
	return members, c.do(ctx, http.MethodGet, groupPath(group)+"/members", nil, &members)
}

// CreateInvite makes an invite link. The returned invite's URL and Code are
// shown only this once.
func (c *Client) CreateInvite(ctx context.Context, group string, req api.CreateInviteRequest) (api.Invite, error) {
	var inv api.Invite
	return inv, c.do(ctx, http.MethodPost, groupPath(group)+"/invites", req, &inv)
}

// ListInvites lists a group's invites that can still be accepted.
func (c *Client) ListInvites(ctx context.Context, group string) ([]api.Invite, error) {
	var invites []api.Invite
	return invites, c.do(ctx, http.MethodGet, groupPath(group)+"/invites", nil, &invites)
}

func (c *Client) RevokeInvite(ctx context.Context, group string, id int64) error {
	return c.do(ctx, http.MethodDelete, groupPath(group)+"/invites/"+strconv.FormatInt(id, 10), nil, nil)
}

func (c *Client) InvitePreview(ctx context.Context, code string) (api.InvitePreview, error) {
	var p api.InvitePreview
	return p, c.do(ctx, http.MethodGet, "/v1/invites/"+url.PathEscape(code), nil, &p)
}

func (c *Client) AcceptInvite(ctx context.Context, code string) (api.Group, error) {
	var g api.Group
	return g, c.do(ctx, http.MethodPost, "/v1/invites/"+url.PathEscape(code)+"/accept", nil, &g)
}

func (c *Client) SetMemberRole(ctx context.Context, group, handle, role string) (api.Member, error) {
	var m api.Member
	return m, c.do(ctx, http.MethodPatch, groupPath(group)+"/members/"+url.PathEscape(handle), api.SetRoleRequest{Role: role}, &m)
}

func (c *Client) RemoveMember(ctx context.Context, group, handle string) error {
	return c.do(ctx, http.MethodDelete, groupPath(group)+"/members/"+url.PathEscape(handle), nil, nil)
}

// TransferGroup hands a group's primary ownership to another of its owners.
func (c *Client) TransferGroup(ctx context.Context, group, handle string) (api.Group, error) {
	var g api.Group
	return g, c.do(ctx, http.MethodPut, groupPath(group)+"/primary-owner", api.TransferRequest{Handle: handle}, &g)
}

func (c *Client) GetGroup(ctx context.Context, group string) (api.Group, error) {
	var g api.Group
	return g, c.do(ctx, http.MethodGet, groupPath(group), nil, &g)
}
